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
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/FriedJannik/aas-go-sdk/jsonization"
	"github.com/FriedJannik/aas-go-sdk/types"
	"github.com/eclipse-basyx/basyx-go-components/internal/common"
	"github.com/eclipse-basyx/basyx-go-components/internal/common/model/grammar"
)

// Checker evaluates the contracts of Operation invocations.
type Checker struct {
	db       RowQueryer
	elements ElementReader
	shells   ShellReader
}

// NewChecker creates a Checker. db must see the delegate's writes, so it must
// not be a lagging read replica. shells may be nil if no AAS can be read.
func NewChecker(db RowQueryer, elements ElementReader, shells ShellReader) *Checker {
	return &Checker{db: db, elements: elements, shells: shells}
}

// Invocation is one call of an Operation with contracts.
type Invocation struct {
	Contracts Set
	Target    Target
	Request   []types.IOperationVariable
	// RequestInoutput are the inoutput variables of the request.
	RequestInoutput []types.IOperationVariable
}

// Violation is a contract that does not hold. An empty Reason means that it
// evaluated to false; otherwise it could not be evaluated, and Reason says why.
type Violation struct {
	Contract Contract
	Reason   string
}

// Outcome is the result of checking the contracts of one kind.
type Outcome struct {
	Kind             Kind
	OperationIDShort string
	Violations       []Violation
}

// Holds reports whether every contract holds.
func (o Outcome) Holds() bool {
	return len(o.Violations) == 0
}

// Enabled reports whether contract checking is switched on in ctx's configuration.
func Enabled(ctx context.Context) bool {
	cfg, ok := common.ConfigFromContext(ctx)
	return !ok || cfg.Contracts.Enabled
}

// ResolveTarget returns the target of an invocation of the Submodel. If the
// call did not come through an AAS superpath and a contract uses $aas, the
// single AAS that references the Submodel is looked up.
func (c *Checker) ResolveTarget(ctx context.Context, set Set, submodelID string, aasID string) (Target, error) {
	if aasID != "" || !set.usesAAS() {
		return Target{SubmodelID: submodelID, AASID: aasID}, nil
	}
	return resolveAAS(ctx, c.db, submodelID)
}

func (s Set) usesAAS() bool {
	return slices.ContainsFunc(append(slices.Clone(s.Preconditions), s.Postconditions...), func(contract Contract) bool {
		return usesRoot(contract.Expression, rootAAS)
	})
}

// NeedsSnapshot reports whether a postcondition reads a value through $old.
func (s Set) NeedsSnapshot() bool {
	return !anchorsOf(s.Postconditions).isEmpty()
}

// CheckPreconditions evaluates the preconditions against the request.
func (c *Checker) CheckPreconditions(ctx context.Context, invocation Invocation) (Outcome, error) {
	phaseScope := scope{variables: variableValues(invocation.Request, invocation.RequestInoutput)}
	return c.evaluatePhase(ctx, Precondition, invocation, invocation.Contracts.Preconditions, phaseScope)
}

// CaptureSnapshot reads the state that the postconditions read through $old.
// It returns nil if they read none.
func (c *Checker) CaptureSnapshot(ctx context.Context, invocation Invocation) (*Snapshot, error) {
	needed := anchorsOf(invocation.Contracts.Postconditions)
	if needed.isEmpty() {
		return nil, nil
	}
	return captureSnapshot(ctx, c.elements, c.shells, invocation.Target, needed, variableValues(invocation.Request, invocation.RequestInoutput))
}

// CheckPostconditions evaluates the postconditions against the delegate's
// OperationResult payload and the snapshot taken at invocation time.
func (c *Checker) CheckPostconditions(ctx context.Context, invocation Invocation, result map[string]any, snapshot *Snapshot) (Outcome, error) {
	outputs, err := resultVariables(result, "outputArguments")
	if err != nil {
		return Outcome{}, err
	}
	inoutputs, err := resultVariables(result, "inoutputArguments")
	if err != nil {
		return Outcome{}, err
	}
	phaseScope := scope{
		variables: variableValues(invocation.Request, inoutputs, outputs),
		old:       snapshot,
	}
	return c.evaluatePhase(ctx, Postcondition, invocation, invocation.Contracts.Postconditions, phaseScope)
}

func (c *Checker) evaluatePhase(ctx context.Context, kind Kind, invocation Invocation, contracts []Contract, phaseScope scope) (Outcome, error) {
	violations, err := evaluateContracts(ctx, c.db, invocation.Target, contracts, phaseScope, callerAccessRules)
	if err != nil {
		return Outcome{}, err
	}
	return Outcome{Kind: kind, OperationIDShort: invocation.Contracts.OperationIDShort, Violations: violations}, nil
}

// evaluateContracts decides what it can in memory (step 1) and the rest with
// one query (step 2). It returns the violations ordered by contract index.
func evaluateContracts(ctx context.Context, db RowQueryer, target Target, contracts []Contract, phaseScope scope, access accessRules) ([]Violation, error) {
	expansion := newExpander(phaseScope, maxExpandedComparisons(ctx))
	options := simplifyOptions(ctx)
	var violations []Violation
	var residuals []residual
	for _, contract := range contracts {
		item, violation, decided := reduceContract(expansion, options, target, contract)
		if violation != nil {
			violations = append(violations, *violation)
		}
		if !decided {
			residuals = append(residuals, item)
		}
	}
	if len(residuals) > 0 {
		results, err := evaluateResiduals(ctx, db, target, residuals, access)
		if err != nil {
			return nil, err
		}
		for index, holds := range results {
			if !holds {
				violations = append(violations, Violation{Contract: residuals[index].contract})
			}
		}
	}
	slices.SortFunc(violations, func(a, b Violation) int { return a.Contract.Index - b.Contract.Index })
	return violations, nil
}

// reduceContract applies step 1 (sections 3.8.2–3.8.4) to one contract. It
// returns a violation if the contract is decided false or cannot be evaluated,
// and decided=false with the residual if the database must decide it.
func reduceContract(expansion *expander, options grammar.SimplifyOptions, target Target, contract Contract) (residual, *Violation, bool) {
	if usesRoot(contract.Expression, rootAAS) && target.AASID == "" {
		return residual{}, &Violation{Contract: contract, Reason: target.AASReason}, true
	}
	expanded, err := expansion.expand(contract.Expression)
	if errors.Is(err, errComparisonLimit) {
		return residual{}, &Violation{Contract: contract, Reason: err.Error()}, true
	}
	if err != nil {
		return residual{}, &Violation{Contract: contract, Reason: fmt.Sprintf("its operands cannot be resolved: %v", err)}, true
	}
	simplified, decision := expanded.SimplifyForBackendFilterWithOptions(func(grammar.AttributeValue) any { return nil }, options)
	switch decision {
	case grammar.SimplifyTrue:
		return residual{}, nil, true
	case grammar.SimplifyFalse:
		return residual{}, &Violation{Contract: contract}, true
	case grammar.SimplifyIndeterminate:
		return residual{}, &Violation{Contract: contract, Reason: "its operands cannot be compared"}, true
	default:
		return residual{contract: contract, expression: simplified, usesAAS: usesRoot(simplified, rootAAS)}, nil, false
	}
}

func maxExpandedComparisons(ctx context.Context) int {
	if cfg, ok := common.ConfigFromContext(ctx); ok && cfg.Contracts.MaxExpandedComparisons > 0 {
		return cfg.Contracts.MaxExpandedComparisons
	}
	return common.DefaultContractsMaxExpandedComparisons
}

func simplifyOptions(ctx context.Context) grammar.SimplifyOptions {
	options := grammar.DefaultSimplifyOptions()
	if cfg, ok := common.ConfigFromContext(ctx); ok {
		options.EnableImplicitCasts = cfg.General.EnableImplicitCasts
	}
	return options
}

// variableValues returns the values of the given operation variables, whose
// idShorts $ov paths start with.
func variableValues(groups ...[]types.IOperationVariable) []types.ISubmodelElement {
	var values []types.ISubmodelElement
	for _, group := range groups {
		for _, variable := range group {
			if variable != nil && variable.Value() != nil {
				values = append(values, variable.Value())
			}
		}
	}
	return values
}

func resultVariables(result map[string]any, field string) ([]types.IOperationVariable, error) {
	raw, ok := result[field].([]any)
	if !ok {
		return nil, nil
	}
	variables := make([]types.IOperationVariable, 0, len(raw))
	for index, item := range raw {
		variable, err := jsonization.OperationVariableFromJsonable(item)
		if err != nil {
			return nil, fmt.Errorf("SMREPO-CONTRACT-RESULTVAR %s[%d]: %w", field, index, err)
		}
		variables = append(variables, variable)
	}
	return variables, nil
}
