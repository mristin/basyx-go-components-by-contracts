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
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/eclipse-basyx/basyx-go-components/internal/common/model/grammar"
)

const (
	rootOV  = grammar.OperationVariableRoot
	rootSM  = "$sm"
	rootSME = "$sme"
	rootAAS = "$aas"
)

// pathToken is one step of an idShortPath or attribute path: a name, an
// index [n] or a wildcard [].
type pathToken struct {
	name     string
	index    int
	isIndex  bool
	wildcard bool
}

func (t pathToken) render(first bool) string {
	switch {
	case t.wildcard:
		return "[]"
	case t.isIndex:
		return "[" + strconv.Itoa(t.index) + "]"
	case first:
		return t.name
	default:
		return "." + t.name
	}
}

// operand is a parsed $field of a contract.
type operand struct {
	field     grammar.ModelStringPattern
	old       bool
	root      string
	path      []pathToken
	attribute []pathToken
}

func (o operand) inMemory() bool {
	return o.old || o.root == rootOV
}

// rootLabel is the root including the $old. prefix, e.g. "$old.$sme".
func (o operand) rootLabel() string {
	if o.old {
		return grammar.OldFieldPrefix + o.root
	}
	return o.root
}

// pathString renders the first n tokens of the idShortPath.
func (o operand) pathString(n int) string {
	return renderTokens(o.path[:n])
}

func renderTokens(tokens []pathToken) string {
	rendered := make([]string, 0, len(tokens))
	for i, token := range tokens {
		rendered = append(rendered, token.render(i == 0))
	}
	return strings.Join(rendered, "")
}

// wildcardKey identifies a wildcard of the idShortPath by the field prefix up
// to and including it, e.g. "$old.$sme.Batches[]". $match correlates
// wildcards with the same key.
func (o operand) wildcardKey(tokenIndex int) string {
	return o.rootLabel() + "." + o.pathString(tokenIndex+1)
}

// attributeWildcardKey identifies a wildcard of the attribute path.
func (o operand) attributeWildcardKey(tokenIndex int) string {
	prefix := o.rootLabel()
	if len(o.path) > 0 {
		prefix += "." + o.pathString(len(o.path))
	}
	return prefix + "#" + renderTokens(o.attribute[:tokenIndex+1])
}

func parseOperand(field grammar.ModelStringPattern) (operand, error) {
	inner, old := grammar.SplitOldField(field)
	prefix, attribute, found := strings.Cut(string(inner), "#")
	if !found {
		return operand{}, fmt.Errorf("field %q has no attribute", field)
	}
	root, rawPath, _ := strings.Cut(prefix, ".")
	path, err := tokenizePath(rawPath)
	if err != nil {
		return operand{}, fmt.Errorf("field %q: %w", field, err)
	}
	attributeTokens, err := tokenizePath(normalizeReferenceShorthand(attribute))
	if err != nil {
		return operand{}, fmt.Errorf("field %q: %w", field, err)
	}
	return operand{field: field, old: old, root: root, path: path, attribute: attributeTokens}, nil
}

// normalizeReferenceShorthand expands semanticId, supplementalSemanticIds and
// externalSubjectId to the explicit key they denote, as the SQL translator does.
func normalizeReferenceShorthand(attribute string) string {
	if strings.Contains(attribute, ".keys[") || strings.HasSuffix(attribute, ".type") {
		return attribute
	}
	if strings.HasSuffix(attribute, "semanticId") || strings.HasSuffix(attribute, "externalSubjectId") {
		return attribute + ".keys[0].value"
	}
	last := attribute[strings.LastIndex(attribute, ".")+1:]
	if last == "supplementalSemanticIds" {
		return attribute + "[].keys[0].value"
	}
	if strings.HasPrefix(last, "supplementalSemanticIds[") {
		return attribute + ".keys[0].value"
	}
	return attribute
}

func tokenizePath(raw string) ([]pathToken, error) {
	if raw == "" {
		return nil, nil
	}
	tokens := make([]pathToken, 0, 4)
	for _, segment := range strings.Split(raw, ".") {
		segmentTokens, err := tokenizeSegment(segment)
		if err != nil {
			return nil, err
		}
		tokens = append(tokens, segmentTokens...)
	}
	return tokens, nil
}

func tokenizeSegment(segment string) ([]pathToken, error) {
	name, rest, _ := strings.Cut(segment, "[")
	if name == "" {
		return nil, fmt.Errorf("empty path segment in %q", segment)
	}
	tokens := []pathToken{{name: name}}
	if rest == "" {
		return tokens, nil
	}
	for _, bracket := range strings.Split("["+rest, "[")[1:] {
		content, ok := strings.CutSuffix(bracket, "]")
		if !ok {
			return nil, fmt.Errorf("malformed index in %q", segment)
		}
		if content == "" {
			tokens = append(tokens, pathToken{wildcard: true})
			continue
		}
		index, err := strconv.Atoi(content)
		if err != nil || index < 0 {
			return nil, fmt.Errorf("malformed index in %q", segment)
		}
		tokens = append(tokens, pathToken{index: index, isIndex: true})
	}
	return tokens, nil
}

// collectOperands returns the distinct fields of expression in order of appearance.
func collectOperands(expression grammar.LogicalExpression) ([]operand, error) {
	seen := make(map[grammar.ModelStringPattern]struct{})
	var operands []operand
	var firstErr error
	grammar.VisitLogicalExpressionFields(expression, func(field grammar.ModelStringPattern) {
		if _, duplicate := seen[field]; duplicate || firstErr != nil {
			return
		}
		seen[field] = struct{}{}
		parsed, err := parseOperand(field)
		if err != nil {
			firstErr = err
			return
		}
		operands = append(operands, parsed)
	})
	return operands, firstErr
}

// variableRoles holds the idShorts of an Operation's variables by role.
type variableRoles struct {
	input    map[string]struct{}
	output   map[string]struct{}
	inoutput map[string]struct{}
}

// visible reports whether $ov.name (or $old.$ov.name) may be read in a contract of kind.
func (r variableRoles) visible(name string, kind Kind, old bool) bool {
	_, isInput := r.input[name]
	_, isInoutput := r.inoutput[name]
	_, isOutput := r.output[name]
	if kind == Precondition || old {
		return isInput || isInoutput
	}
	return isInput || isInoutput || isOutput
}

// validateOperand enforces the allowed roots of a contract of kind (sections
// 3.4 and 7.3) and the visibility of operation variables (section 3.1).
func validateOperand(o operand, kind Kind, roles variableRoles) error {
	if kind == Invariant {
		return validateInvariantOperand(o)
	}
	switch o.root {
	case rootOV:
		if len(o.path) > 0 && !roles.visible(o.path[0].name, kind, o.old) {
			return fmt.Errorf("field %q names no operation variable that a %s can read", o.field, strings.ToLower(kind.String()))
		}
	case rootSM, rootSME, rootAAS:
	default:
		return fmt.Errorf("field %q uses the root %s, which is not allowed in contracts", o.field, o.root)
	}
	if o.old && kind == Precondition {
		return fmt.Errorf("field %q uses %s, which is only allowed in postconditions", o.field, grammar.OldFieldPrefix)
	}
	return nil
}

// validateInvariantOperand allows only the current state of the Submodel
// itself: $sm and $sme (section 7.3).
func validateInvariantOperand(o operand) error {
	if o.old {
		return fmt.Errorf("field %q uses %s, which is not allowed in invariants", o.field, grammar.OldFieldPrefix)
	}
	if o.root != rootSM && o.root != rootSME {
		return fmt.Errorf("field %q uses the root %s, which is not allowed in invariants", o.field, o.root)
	}
	return nil
}

// rejectUnsupported refuses valid expressions that the SQL translation cannot
// evaluate correctly yet (sections 3.4 and 7.3).
func rejectUnsupported(expression grammar.LogicalExpression) error {
	if err := rejectCrossElementMatch(expression); err != nil {
		return err
	}
	return rejectFieldToFieldComparison(expression)
}

// rejectFieldToFieldComparison refuses a comparison of two stored fields, such
// as $sme.Inventory.Reserved#value <= $sme.Inventory.Available#value. The SQL
// translation supports only comparisons of a stored field with a value.
// In-memory fields ($ov, $old.) are replaced by values before translation.
func rejectFieldToFieldComparison(expression grammar.LogicalExpression) error {
	isStored := func(field grammar.ModelStringPattern) bool { return !grammar.IsContractOperand(field) }
	left, right, found := grammar.FindFieldToFieldComparison(expression, isStored)
	if !found {
		return nil
	}
	return fmt.Errorf("a comparison of two stored fields (%s, %s) is not supported: the database compares a stored field only with a value", left, right)
}

// rejectCrossElementMatch refuses a $match whose $sme fields name several
// Submodel Elements, e.g. $sme.Batches[].id and $sme.Batches[].status. The SQL
// translation correlates the conditions of a $match on one element only, so
// such a $match would always be false (section 3.4).
func rejectCrossElementMatch(expression grammar.LogicalExpression) error {
	switch {
	case len(expression.And) > 0:
		return rejectCrossElementMatches(expression.And)
	case len(expression.Or) > 0:
		return rejectCrossElementMatches(expression.Or)
	case expression.Not != nil:
		return rejectCrossElementMatch(*expression.Not)
	case len(expression.Match) > 0:
		return rejectMatchOverSeveralElements(grammar.LogicalExpression{Match: expression.Match})
	default:
		return nil
	}
}

func rejectCrossElementMatches(expressions []grammar.LogicalExpression) error {
	for _, expression := range expressions {
		if err := rejectCrossElementMatch(expression); err != nil {
			return err
		}
	}
	return nil
}

func rejectMatchOverSeveralElements(match grammar.LogicalExpression) error {
	operands, err := collectOperands(match)
	if err != nil {
		return err
	}
	elements := make(map[string]struct{})
	for _, o := range operands {
		if !o.old && o.root == rootSME && len(o.path) > 0 {
			elements[o.rootLabel()+"."+o.pathString(len(o.path))] = struct{}{}
		}
	}
	if len(elements) < 2 {
		return nil
	}
	return fmt.Errorf("a $match over several Submodel Elements (%s) is not supported: the database correlates the conditions of a $match on one element only", strings.Join(slices.Sorted(maps.Keys(elements)), ", "))
}
