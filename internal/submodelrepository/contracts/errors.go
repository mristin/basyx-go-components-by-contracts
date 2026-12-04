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

package contracts

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"

	gen "github.com/eclipse-basyx/basyx-go-components/internal/common/model"
)

const componentName = "SMREPO"

// Response maps an outcome with violations to the error response of section 5:
// 400 for preconditions (the client's fault) and 500 for postconditions (the
// supplier's fault), with one message per violated contract.
func Response(outcome Outcome, operation string) gen.ImplResponse {
	status := http.StatusBadRequest
	if outcome.Kind == Postcondition {
		status = http.StatusInternalServerError
	}
	messages := make([]gen.Message, 0, len(outcome.Violations))
	for _, violation := range outcome.Violations {
		messages = append(messages, violationMessage(outcome, violation, status, operation))
	}
	return gen.Response(status, gen.Result{Messages: messages})
}

func violationMessage(outcome Outcome, violation Violation, status int, operation string) gen.Message {
	code, info := violationCode(outcome.Kind, violation.Reason != "")
	subject := fmt.Sprintf("%s of Operation '%s'", label(outcome.Kind, violation.Contract.Index, violation.Contract.Name), outcome.OperationIDShort)
	text := fmt.Sprintf("%s %s violated: %s", code, subject, violation.Contract.Source)
	if violation.Reason != "" {
		text = fmt.Sprintf("%s %s cannot be evaluated: %s", code, subject, violation.Reason)
	}
	return gen.NewErrorMessage(text, strconv.Itoa(status), gen.NewErrorCorrelationID(componentName, status, operation, info))
}

func violationCode(kind Kind, unevaluable bool) (string, string) {
	switch {
	case kind == Precondition && unevaluable:
		return "SMREPO-CONTRACT-PREUNEVALUABLE", "PreconditionUnevaluable"
	case kind == Precondition:
		return "SMREPO-CONTRACT-PREVIOLATED", "PreconditionViolated"
	case unevaluable:
		return "SMREPO-CONTRACT-POSTUNEVALUABLE", "PostconditionUnevaluable"
	default:
		return "SMREPO-CONTRACT-POSTVIOLATED", "PostconditionViolated"
	}
}

// DefectResponse reports a contract that is not well-formed. It is the
// modeller's fault, so it is a server error even before delegation.
func DefectResponse(err error, operation string) gen.ImplResponse {
	if IsUnsupportedOnly(err) {
		return UnsupportedResponse(err, operation)
	}
	return gen.NewErrorResponse(fmt.Errorf("SMREPO-CONTRACT-INVALID %w", err), http.StatusInternalServerError, componentName, operation, "ContractInvalid")
}

// UnsupportedResponse reports contracts that are valid but that this server
// cannot evaluate correctly yet: a server defect, hence 500.
func UnsupportedResponse(err error, operation string) gen.ImplResponse {
	if !errors.Is(err, ErrUnsupportedContract) {
		err = fmt.Errorf("%w %w", ErrUnsupportedContract, err)
	}
	return gen.NewErrorResponse(err, http.StatusInternalServerError, componentName, operation, "ContractUnsupported")
}

// SnapshotResponse reports that the state at invocation time could not be captured or stored.
func SnapshotResponse(err error, operation string) gen.ImplResponse {
	return gen.NewErrorResponse(fmt.Errorf("SMREPO-CONTRACT-SNAPSHOT %w", err), http.StatusInternalServerError, componentName, operation, "ContractSnapshot")
}

// EvaluationErrorResponse reports that the contracts could not be checked
// because of an infrastructure failure, such as a failed database query.
func EvaluationErrorResponse(err error, operation string) gen.ImplResponse {
	return gen.NewErrorResponse(fmt.Errorf("SMREPO-CONTRACT-EVALUATE %w", err), http.StatusInternalServerError, componentName, operation, "ContractEvaluation")
}
