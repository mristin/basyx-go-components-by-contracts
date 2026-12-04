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
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/FriedJannik/aas-go-sdk/types"
	"github.com/eclipse-basyx/basyx-go-components/internal/common"
	"github.com/eclipse-basyx/basyx-go-components/internal/common/model/grammar"
)

// Contract is one pre- or postcondition of an Operation, or one invariant of
// a Submodel.
type Contract struct {
	Kind Kind
	// Index is the 1-based position among the contracts of the same kind.
	Index int
	// Name is the Qualifier/type, unique among the qualifiers of the element.
	Name       string
	Source     string
	Expression grammar.LogicalExpression
}

// label names a contract in messages, e.g. "Precondition 2 'Pre_InStock'".
func label(kind Kind, index int, name string) string {
	if name == "" {
		return fmt.Sprintf("%s %d", kind, index)
	}
	return fmt.Sprintf("%s %d '%s'", kind, index, name)
}

// Label names the contract in messages.
func (c Contract) Label() string {
	return label(c.Kind, c.Index, c.Name)
}

// Set holds the contracts of one Operation in declaration order.
type Set struct {
	OperationIDShort string
	Preconditions    []Contract
	Postconditions   []Contract
}

// IsEmpty reports whether the Operation declares no contracts.
func (s Set) IsEmpty() bool {
	return len(s.Preconditions) == 0 && len(s.Postconditions) == 0
}

// DefectError reports a contract that is not well-formed (a modelling error).
type DefectError struct {
	Kind   Kind
	Index  int
	Name   string
	Reason string
}

func (e *DefectError) Error() string {
	return fmt.Sprintf("%s is invalid: %s", label(e.Kind, e.Index, e.Name), e.Reason)
}

// UnsupportedError reports a valid contract that the server cannot evaluate
// correctly yet. It is the server's fault, not the modeller's (section 5).
type UnsupportedError struct {
	Kind   Kind
	Index  int
	Name   string
	Reason string
}

func (e *UnsupportedError) Error() string {
	return fmt.Sprintf("%s is not supported by this server: %s", label(e.Kind, e.Index, e.Name), e.Reason)
}

// ErrUnsupportedContract marks a contract set that is valid but that the
// server cannot evaluate.
var ErrUnsupportedContract = errors.New("SMREPO-CONTRACT-UNSUPPORTED")

// IsUnsupportedOnly reports whether err holds unsupported contracts but no
// defective one, so the server rather than the modeller is at fault.
func IsUnsupportedOnly(err error) bool {
	var defect *DefectError
	var unsupported *UnsupportedError
	return errors.As(err, &unsupported) && !errors.As(err, &defect)
}

// Parse reads and validates the contracts of operation (sections 2 and 3.4).
// Index is the 1-based position among the contracts of the same kind,
// defective ones included.
func Parse(operation types.IOperation) (Set, error) {
	set := Set{OperationIDShort: idShortOf(operation)}
	parser := newContractParser(operation.Qualifiers(), rolesOf(operation))
	var defects []error
	indices := map[Kind]int{}
	for _, qualifier := range operation.Qualifiers() {
		kind, ok := kindOfQualifier(qualifier)
		if !ok || kind == Invariant {
			continue
		}
		indices[kind]++
		contract, err := parser.parse(qualifier, kind, indices[kind])
		if err != nil {
			defects = append(defects, err)
			continue
		}
		if kind == Precondition {
			set.Preconditions = append(set.Preconditions, contract)
		} else {
			set.Postconditions = append(set.Postconditions, contract)
		}
	}
	return set, errors.Join(defects...)
}

// contractParser parses the contract qualifiers of one element.
type contractParser struct {
	roles variableRoles
	// typeCounts counts the qualifiers of the element per Qualifier/type.
	typeCounts map[string]int
}

func newContractParser(qualifiers []types.IQualifier, roles variableRoles) contractParser {
	typeCounts := make(map[string]int, len(qualifiers))
	for _, qualifier := range qualifiers {
		if qualifier != nil {
			typeCounts[qualifier.Type()]++
		}
	}
	return contractParser{roles: roles, typeCounts: typeCounts}
}

// validateName checks that the Qualifier/type names the contract: it starts
// with the prefix of its kind and is unique among the qualifiers of the
// element (section 2.1, AASd-021).
func (p contractParser) validateName(name string, kind Kind) error {
	prefix := kind.TypePrefix()
	if len(name) <= len(prefix) || !strings.HasPrefix(name, prefix) {
		return fmt.Errorf("type must be '%s' followed by the name of the %s", prefix, strings.ToLower(kind.String()))
	}
	if p.typeCounts[name] > 1 {
		return fmt.Errorf("type '%s' is not unique among the qualifiers of the element", name)
	}
	return nil
}

func (p contractParser) parse(qualifier types.IQualifier, kind Kind, index int) (Contract, error) {
	name := qualifier.Type()
	defect := func(format string, args ...any) error {
		return &DefectError{Kind: kind, Index: index, Name: name, Reason: fmt.Sprintf(format, args...)}
	}
	if err := p.validateName(name, kind); err != nil {
		return Contract{}, defect("%v", err)
	}
	if qualifier.ValueType() != types.DataTypeDefXSDString {
		return Contract{}, defect("valueType must be xs:string")
	}
	if qualifier.Value() == nil {
		return Contract{}, defect("value is missing")
	}
	source := *qualifier.Value()
	var expression grammar.LogicalExpression
	if err := json.Unmarshal([]byte(source), &expression); err != nil {
		return Contract{}, defect("value is not a LogicalExpression: %v", err)
	}
	if containsAttribute(expression) {
		return Contract{}, defect("$attribute operands are not supported in contracts")
	}
	operands, err := collectOperands(expression)
	if err != nil {
		return Contract{}, defect("%v", err)
	}
	for _, o := range operands {
		if err := validateOperand(o, kind, p.roles); err != nil {
			return Contract{}, defect("%v", err)
		}
	}
	if err := rejectUnsupported(expression); err != nil {
		return Contract{}, &UnsupportedError{Kind: kind, Index: index, Name: name, Reason: err.Error()}
	}
	return Contract{Kind: kind, Index: index, Name: name, Source: source, Expression: expression}, nil
}

func idShortOf(referable types.IReferable) string {
	if referable == nil || referable.IDShort() == nil {
		return ""
	}
	return *referable.IDShort()
}

func rolesOf(operation types.IOperation) variableRoles {
	return variableRoles{
		input:    variableNames(operation.InputVariables()),
		output:   variableNames(operation.OutputVariables()),
		inoutput: variableNames(operation.InoutputVariables()),
	}
}

func variableNames(variables []types.IOperationVariable) map[string]struct{} {
	names := make(map[string]struct{}, len(variables))
	for _, variable := range variables {
		if variable == nil || variable.Value() == nil {
			continue
		}
		if name := idShortOf(variable.Value()); name != "" {
			names[name] = struct{}{}
		}
	}
	return names
}

// ValidateElements validates the contracts of every Operation among elements
// and their descendants, and refuses invariants on them (section 7.2). It
// returns a 400 Bad Request error for the first invalid element (section 2.2).
func ValidateElements(elements []types.ISubmodelElement) error {
	return walkElements(elements, validateOwnContracts)
}

// ValidateElement validates the contracts of element and its descendants.
func ValidateElement(element types.ISubmodelElement) error {
	return ValidateElements([]types.ISubmodelElement{element})
}

func validateOwnContracts(element types.ISubmodelElement) error {
	if err := rejectElementInvariant(element); err != nil {
		return err
	}
	operation, ok := element.(types.IOperation)
	if !ok || !HasContracts(operation) {
		return nil
	}
	_, err := Parse(operation)
	if IsUnsupportedOnly(err) {
		return fmt.Errorf("%w Operation '%s': %w", ErrUnsupportedContract, idShortOf(operation), err)
	}
	if err != nil {
		return common.NewErrBadRequest(fmt.Sprintf("SMREPO-CONTRACT-INVALID Operation '%s': %v", idShortOf(operation), err))
	}
	return nil
}

// walkElements calls visit for elements and all their descendants, depth first.
func walkElements(elements []types.ISubmodelElement, visit func(types.ISubmodelElement) error) error {
	for _, element := range elements {
		if element == nil {
			continue
		}
		if err := visit(element); err != nil {
			return err
		}
		if err := walkElements(childElements(element), visit); err != nil {
			return err
		}
	}
	return nil
}

// childElements returns the elements an idShortPath can navigate into.
func childElements(element types.ISubmodelElement) []types.ISubmodelElement {
	switch typed := element.(type) {
	case types.ISubmodelElementList:
		return typed.Value()
	case types.ISubmodelElementCollection:
		return typed.Value()
	case types.IEntity:
		return typed.Statements()
	case types.IAnnotatedRelationshipElement:
		children := make([]types.ISubmodelElement, 0, len(typed.Annotations()))
		for _, annotation := range typed.Annotations() {
			children = append(children, annotation)
		}
		return children
	default:
		return nil
	}
}
