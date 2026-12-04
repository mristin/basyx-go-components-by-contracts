/*******************************************************************************
* Copyright (C) 2026 the Eclipse BaSyx Authors and Fraunhofer IESE
*
* Permission is hereby granted, free of charge, to any person obtaining
* a copy of this software and associated documentation files (the
* "Software"), to deal in the Software without restriction, including
* without limitation the rights to use, copy, modify, merge, publish,
* distribute, sublicense, and/or sell copies of the Software, and to
* permit persons to whom the Software is furnished to do so, subject to
* the following conditions:
*
* The above copyright notice and this permission notice shall be
* included in all copies or substantial portions of the Software.
*
* THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND,
* EXPRESS OR IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF
* MERCHANTABILITY, FITNESS FOR A PARTICULAR PURPOSE AND
* NONINFRINGEMENT. IN NO EVENT SHALL THE AUTHORS OR COPYRIGHT HOLDERS BE
* LIABLE FOR ANY CLAIM, DAMAGES OR OTHER LIABILITY, WHETHER IN AN ACTION
* OF CONTRACT, TORT OR OTHERWISE, ARISING FROM, OUT OF OR IN CONNECTION
* WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE SOFTWARE.
*
* SPDX-License-Identifier: MIT
******************************************************************************/

package api

import (
	"context"
	"errors"
	"log/slog"
	"net/http"

	"github.com/FriedJannik/aas-go-sdk/jsonization"
	"github.com/FriedJannik/aas-go-sdk/types"
	aaspersistence "github.com/eclipse-basyx/basyx-go-components/internal/aasrepository/persistence"
	gen "github.com/eclipse-basyx/basyx-go-components/internal/common/model"
	"github.com/eclipse-basyx/basyx-go-components/internal/submodelrepository/contracts"
	persistencepostgresql "github.com/eclipse-basyx/basyx-go-components/internal/submodelrepository/persistence"
)

// invocationScope holds what an invocation's contracts refer to besides the
// Submodel: the decoded AAS identifier of a /shells/{aasIdentifier}/… call,
// already verified to reference the Submodel, or empty.
type invocationScope struct {
	aasIdentifier string
}

// contractRun carries the contracts of one invocation from the precondition
// check to the postcondition check.
type contractRun struct {
	invocation contracts.Invocation
	snapshot   *contracts.Snapshot
}

func newContractChecker(backend *persistencepostgresql.SubmodelDatabase) *contracts.Checker {
	writer := backend.WriterDB()
	if writer == nil {
		return contracts.NewChecker(nil, backend, nil)
	}
	reader := backend.ReaderDB()
	if reader == nil {
		reader = writer
	}
	shells, err := aaspersistence.NewAssetAdministrationShellDatabaseFromPools(writer, reader, string(backend.VerificationMode()))
	if err != nil {
		return contracts.NewChecker(writer, backend, nil)
	}
	return contracts.NewChecker(writer, backend, shells)
}

// parseOperationContracts reads the contracts of the invoked Operation. A
// defective contract is the modeller's fault and yields 500 (section 5).
func parseOperationContracts(ctx context.Context, element types.ISubmodelElement, operation string) (contracts.Set, gen.ImplResponse, bool) {
	invoked, isOperation := element.(types.IOperation)
	if !isOperation || !contracts.Enabled(ctx) || !contracts.HasContracts(invoked) {
		return contracts.Set{}, gen.ImplResponse{}, true
	}
	set, err := contracts.Parse(invoked)
	if err != nil {
		slog.ErrorContext(ctx, "operation contract cannot be evaluated", "error.code", "SMREPO-CONTRACT-INVALID", "error", err)
		return contracts.Set{}, contracts.DefectResponse(err, operation), false
	}
	return set, gen.ImplResponse{}, true
}

// checkInvocationPreconditions evaluates the preconditions before delegation.
// It returns a nil run if the Operation has no contracts.
func (s *SubmodelRepositoryAPIAPIService) checkInvocationPreconditions(
	ctx context.Context,
	prepared preparedOperationDelegation,
	operationRequest gen.OperationRequest,
	operation string,
) (*contractRun, gen.ImplResponse, bool) {
	if prepared.contracts.IsEmpty() {
		return nil, gen.ImplResponse{}, true
	}
	target, err := s.contractChecker.ResolveTarget(ctx, prepared.contracts, prepared.decodedSubmodelIdentifier, prepared.scope.aasIdentifier)
	if err != nil {
		slog.ErrorContext(ctx, "operation contract target resolution failed", "error.code", "SMREPO-CONTRACT-RESOLVEAAS", "error", err)
		return nil, contracts.EvaluationErrorResponse(err, operation), false
	}
	run := &contractRun{invocation: contracts.Invocation{
		Contracts:       prepared.contracts,
		Target:          target,
		Request:         operationRequest.InputArguments,
		RequestInoutput: operationRequest.InoutputArguments,
	}}
	outcome, err := s.contractChecker.CheckPreconditions(ctx, run.invocation)
	if err != nil {
		slog.ErrorContext(ctx, "operation precondition evaluation failed", "error.code", "SMREPO-CONTRACT-EVALPRE", "error", err)
		return nil, contracts.EvaluationErrorResponse(err, operation), false
	}
	if !outcome.Holds() {
		return nil, contracts.Response(outcome, operation), false
	}
	return run, gen.ImplResponse{}, true
}

// captureInvocationSnapshot reads the state that the postconditions read
// through $old., before delegation.
func (s *SubmodelRepositoryAPIAPIService) captureInvocationSnapshot(ctx context.Context, run *contractRun, operation string) (gen.ImplResponse, bool) {
	if run == nil || !run.invocation.Contracts.NeedsSnapshot() {
		return gen.ImplResponse{}, true
	}
	snapshot, err := s.contractChecker.CaptureSnapshot(ctx, run.invocation)
	if err != nil {
		slog.ErrorContext(ctx, "operation contract snapshot capture failed", "error.code", "SMREPO-CONTRACT-SNAPSHOT", "error", err)
		return contracts.SnapshotResponse(err, operation), false
	}
	run.snapshot = snapshot
	return gen.ImplResponse{}, true
}

// persistInvocationSnapshot captures the snapshot of an asynchronous
// invocation and stores it with its running job. On failure the job is failed.
func (s *SubmodelRepositoryAPIAPIService) persistInvocationSnapshot(ctx context.Context, handleID string, run *contractRun, operation string) (gen.ImplResponse, bool) {
	response, ok := s.captureInvocationSnapshot(ctx, run, operation)
	if ok && run != nil && run.snapshot != nil {
		response, ok = s.storeInvocationSnapshot(ctx, handleID, run.snapshot, operation)
	}
	if !ok {
		s.failPreparedOperationAsync(ctx, handleID, gen.EXECUTIONSTATE_FAILED, response, "SMREPO-CONTRACT-PERSISTSNAPSHOTFAILURE")
	}
	return response, ok
}

func (s *SubmodelRepositoryAPIAPIService) storeInvocationSnapshot(ctx context.Context, handleID string, snapshot *contracts.Snapshot, operation string) (gen.ImplResponse, bool) {
	encoded, err := snapshot.Encode()
	if err == nil {
		err = s.asyncJobManager.PutSnapshot(ctx, handleID, encoded)
	}
	if err != nil {
		slog.ErrorContext(ctx, "operation contract snapshot persistence failed", "error.code", "SMREPO-CONTRACT-SNAPSHOT", "async_job.handle_id", handleID, "error", err)
		return contracts.SnapshotResponse(err, operation), false
	}
	return gen.ImplResponse{}, true
}

// loadInvocationSnapshot reads the snapshot of an asynchronous invocation
// from its running job.
func (s *SubmodelRepositoryAPIAPIService) loadInvocationSnapshot(ctx context.Context, handleID string, run *contractRun, operation string) (gen.ImplResponse, bool) {
	if run == nil || !run.invocation.Contracts.NeedsSnapshot() {
		return gen.ImplResponse{}, true
	}
	encoded, found, err := s.asyncJobManager.Snapshot(ctx, handleID)
	if err == nil && !found {
		err = errSnapshotMissing
	}
	if err == nil {
		run.snapshot, err = contracts.DecodeSnapshot(encoded)
	}
	if err != nil {
		slog.ErrorContext(ctx, "operation contract snapshot load failed", "error.code", "SMREPO-CONTRACT-SNAPSHOT", "async_job.handle_id", handleID, "error", err)
		return contracts.SnapshotResponse(err, operation), false
	}
	return gen.ImplResponse{}, true
}

// checkInvocationPostconditions evaluates the postconditions after a
// successful delegation. Every other outcome passes through unchanged (section 1.1).
func (s *SubmodelRepositoryAPIAPIService) checkInvocationPostconditions(ctx context.Context, run *contractRun, result gen.ImplResponse, operation string) gen.ImplResponse {
	payload, ok := result.Body.(map[string]any)
	if run == nil || len(run.invocation.Contracts.Postconditions) == 0 || result.Code != http.StatusOK || !ok || !isSuccessfulOperationResult(payload) {
		return result
	}
	outcome, err := s.contractChecker.CheckPostconditions(ctx, run.invocation, payload, run.snapshot)
	if err != nil {
		slog.ErrorContext(ctx, "operation postcondition evaluation failed", "error.code", "SMREPO-CONTRACT-EVALPOST", "error", err)
		return contracts.EvaluationErrorResponse(err, operation)
	}
	if !outcome.Holds() {
		slog.WarnContext(ctx, "delegated operation violated a postcondition", "error.code", "SMREPO-CONTRACT-POSTVIOLATED")
		return contracts.Response(outcome, operation)
	}
	return result
}

func isSuccessfulOperationResult(payload map[string]any) bool {
	success, _ := payload["success"].(bool)
	return payload["executionState"] == string(gen.EXECUTIONSTATE_COMPLETED) && success
}

var errSnapshotMissing = errors.New("SMREPO-CONTRACT-SNAPSHOTMISSING the snapshot of the running invocation is missing")

// checkAsyncPostconditions evaluates the postconditions of an asynchronous
// invocation before its job leaves Running, so its snapshot is still stored (section 4.2).
func (s *SubmodelRepositoryAPIAPIService) checkAsyncPostconditions(ctx context.Context, handleID string, run *contractRun, finalResult map[string]any, operation string) (gen.ImplResponse, bool) {
	if run == nil || len(run.invocation.Contracts.Postconditions) == 0 || !isSuccessfulOperationResult(finalResult) {
		return gen.ImplResponse{}, true
	}
	if response, ok := s.loadInvocationSnapshot(ctx, handleID, run, operation); !ok {
		return response, false
	}
	checked := s.checkInvocationPostconditions(ctx, run, gen.Response(http.StatusOK, finalResult), operation)
	return checked, checked.Code == http.StatusOK
}

// rejectInvalidContracts refuses to store an Operation whose contracts are
// defective, so modelling errors surface at write time (section 2).
func rejectInvalidContracts(ctx context.Context, elements []types.ISubmodelElement, operation string) (gen.ImplResponse, bool) {
	if !contracts.Enabled(ctx) {
		return gen.ImplResponse{}, true
	}
	err := contracts.ValidateElements(elements)
	if errors.Is(err, contracts.ErrUnsupportedContract) {
		slog.ErrorContext(ctx, "operation contract is not supported by this server", "error.code", "SMREPO-CONTRACT-UNSUPPORTED", "error", err)
		return contracts.UnsupportedResponse(err, operation), false
	}
	if err != nil {
		return newAPIErrorResponse(err, http.StatusBadRequest, operation, "InvalidOperationContract"), false
	}
	return gen.ImplResponse{}, true
}

func rejectInvalidSubmodelContracts(ctx context.Context, submodel types.ISubmodel, operation string) (gen.ImplResponse, bool) {
	if submodel == nil {
		return gen.ImplResponse{}, true
	}
	return rejectInvalidContracts(ctx, submodel.SubmodelElements(), operation)
}

func rejectInvalidElementContracts(ctx context.Context, element types.ISubmodelElement, operation string) (gen.ImplResponse, bool) {
	if element == nil {
		return gen.ImplResponse{}, true
	}
	return rejectInvalidContracts(ctx, []types.ISubmodelElement{element}, operation)
}

// rejectInvalidMetadataPatchContracts validates the contracts an element would
// have after a metadata patch that changes its qualifiers: those of an
// Operation, and the refusal of invariants on any element.
func (s *SubmodelRepositoryAPIAPIService) rejectInvalidMetadataPatchContracts(ctx context.Context, submodelID string, idShortPath string, patchJSON map[string]any, operation string) (gen.ImplResponse, bool) {
	if _, changesQualifiers := patchJSON["qualifiers"]; !changesQualifiers || !contracts.Enabled(ctx) {
		return gen.ImplResponse{}, true
	}
	existing, err := s.submodelBackend.GetSubmodelElement(ctx, submodelID, idShortPath, false, "")
	if err != nil {
		return gen.ImplResponse{}, true
	}
	existingJSON, err := jsonization.ToJsonable(existing)
	if err != nil {
		return newAPIErrorResponse(err, http.StatusInternalServerError, operation, "ToJsonableCurrentSubmodelElement"), false
	}
	merged, err := jsonization.SubmodelElementFromJsonable(mergeSubmodelElementPatch(existingJSON, patchJSON))
	if err != nil {
		return newAPIErrorResponse(err, http.StatusBadRequest, operation, "InvalidPatchedSubmodelElement"), false
	}
	return rejectInvalidElementContracts(ctx, merged, operation)
}
