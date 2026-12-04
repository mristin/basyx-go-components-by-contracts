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
	"strconv"
	"strings"

	"github.com/eclipse-basyx/basyx-go-components/internal/common/model/grammar"
)

// errComparisonLimit reports that a phase would expand to more comparisons than allowed.
var errComparisonLimit = errors.New("the contract expands to more comparisons than contracts.maxExpandedComparisons allows")

// selection binds every in-memory field of one copy to exactly one match.
type selection map[grammar.ModelStringPattern]match

// expander replaces in-memory fields by literals (section 3.8.3).
type expander struct {
	scope       scope
	cache       map[grammar.ModelStringPattern][]match
	limit       int
	comparisons int
}

func newExpander(phaseScope scope, limit int) *expander {
	return &expander{scope: phaseScope, cache: make(map[grammar.ModelStringPattern][]match), limit: limit}
}

func (e *expander) matches(o operand) []match {
	if cached, ok := e.cache[o.field]; ok {
		return cached
	}
	resolved := e.scope.resolve(o)
	e.cache[o.field] = resolved
	return resolved
}

func (e *expander) expand(expression grammar.LogicalExpression) (grammar.LogicalExpression, error) {
	switch {
	case len(expression.And) > 0:
		children, err := e.expandAll(expression.And)
		return grammar.LogicalExpression{And: children}, err
	case len(expression.Or) > 0:
		children, err := e.expandAll(expression.Or)
		return grammar.LogicalExpression{Or: children}, err
	case expression.Not != nil:
		child, err := e.expand(*expression.Not)
		return grammar.LogicalExpression{Not: &child}, err
	case len(expression.Match) > 0:
		return e.expandMatch(expression.Match)
	default:
		return e.expandComparison(expression)
	}
}

func (e *expander) expandAll(expressions []grammar.LogicalExpression) ([]grammar.LogicalExpression, error) {
	expanded := make([]grammar.LogicalExpression, 0, len(expressions))
	for _, expression := range expressions {
		child, err := e.expand(expression)
		if err != nil {
			return nil, err
		}
		expanded = append(expanded, child)
	}
	return expanded, nil
}

// expandComparison makes one copy of a comparison per combination of the
// matches of its in-memory fields; an empty set makes it false.
func (e *expander) expandComparison(comparison grammar.LogicalExpression) (grammar.LogicalExpression, error) {
	fields, err := inMemoryOperands(comparison)
	if err != nil || len(fields) == 0 {
		return comparison, err
	}
	selections, err := e.selections(fields, false, 1)
	if err != nil {
		return grammar.LogicalExpression{}, err
	}
	copies := make([]grammar.LogicalExpression, 0, len(selections))
	for _, chosen := range selections {
		copies = append(copies, substituteLogical(comparison, chosen))
	}
	return disjunction(copies), nil
}

// expandMatch chooses the positions once for the whole $match, so that every
// occurrence of a wildcard is bound to the same item in all its conditions.
func (e *expander) expandMatch(conditions []grammar.MatchExpression) (grammar.LogicalExpression, error) {
	original := grammar.LogicalExpression{Match: conditions}
	fields, err := inMemoryOperands(original)
	if err != nil || len(fields) == 0 {
		return original, err
	}
	selections, err := e.selections(fields, true, countMatchComparisons(conditions))
	if err != nil {
		return grammar.LogicalExpression{}, err
	}
	copies := make([]grammar.LogicalExpression, 0, len(selections))
	for _, chosen := range selections {
		copies = append(copies, grammar.LogicalExpression{Match: substituteMatches(conditions, chosen)})
	}
	return disjunction(copies), nil
}

// selections enumerates the bindings of fields to matches. With correlated,
// matches whose wildcard positions disagree are not combined.
func (e *expander) selections(fields []operand, correlated bool, comparisonsPerCopy int) ([]selection, error) {
	candidates := make([][]match, len(fields))
	for index, field := range fields {
		candidates[index] = e.matches(field)
		if len(candidates[index]) == 0 {
			return nil, nil
		}
	}
	enumeration := &selectionEnumeration{
		expander:           e,
		fields:             fields,
		candidates:         candidates,
		correlated:         correlated,
		comparisonsPerCopy: comparisonsPerCopy,
		current:            make(selection, len(fields)),
	}
	err := enumeration.choose(0, map[string]int{})
	return enumeration.selections, err
}

// selectionEnumeration backtracks over the candidate matches of each field.
type selectionEnumeration struct {
	expander           *expander
	fields             []operand
	candidates         [][]match
	correlated         bool
	comparisonsPerCopy int
	current            selection
	selections         []selection
}

func (s *selectionEnumeration) choose(index int, assigned map[string]int) error {
	if index == len(s.fields) {
		return s.emit()
	}
	for _, candidate := range s.candidates[index] {
		extended, consistent := assignPositions(assigned, candidate.positions, s.correlated)
		if !consistent {
			continue
		}
		s.current[s.fields[index].field] = candidate
		if err := s.choose(index+1, extended); err != nil {
			return err
		}
	}
	return nil
}

func (s *selectionEnumeration) emit() error {
	s.expander.comparisons += s.comparisonsPerCopy
	if s.expander.comparisons > s.expander.limit {
		return errComparisonLimit
	}
	s.selections = append(s.selections, cloneSelection(s.current))
	return nil
}

func assignPositions(assigned map[string]int, positions map[string]int, correlated bool) (map[string]int, bool) {
	if !correlated || len(positions) == 0 {
		return assigned, true
	}
	for key, position := range positions {
		if bound, ok := assigned[key]; ok && bound != position {
			return nil, false
		}
	}
	return withPositions(assigned, positions), true
}

func withPositions(assigned map[string]int, positions map[string]int) map[string]int {
	extended := make(map[string]int, len(assigned)+len(positions))
	for key, position := range assigned {
		extended[key] = position
	}
	for key, position := range positions {
		extended[key] = position
	}
	return extended
}

func cloneSelection(source selection) selection {
	clone := make(selection, len(source))
	for field, chosen := range source {
		clone[field] = chosen
	}
	return clone
}

func countMatchComparisons(conditions []grammar.MatchExpression) int {
	count := 0
	for _, condition := range conditions {
		if len(condition.Match) > 0 {
			count += countMatchComparisons(condition.Match)
			continue
		}
		count++
	}
	return count
}

func disjunction(copies []grammar.LogicalExpression) grammar.LogicalExpression {
	switch len(copies) {
	case 0:
		return booleanExpression(false)
	case 1:
		return copies[0]
	default:
		return grammar.LogicalExpression{Or: copies}
	}
}

func booleanExpression(value bool) grammar.LogicalExpression {
	return grammar.LogicalExpression{Boolean: &value}
}

func inMemoryOperands(expression grammar.LogicalExpression) ([]operand, error) {
	operands, err := collectOperands(expression)
	if err != nil {
		return nil, err
	}
	inMemory := operands[:0]
	for _, o := range operands {
		if o.inMemory() {
			inMemory = append(inMemory, o)
		}
	}
	return inMemory, nil
}

// containsAttribute reports whether expression has an $attribute operand. An
// $attribute object has exactly one member, so its key only occurs unescaped.
func containsAttribute(expression grammar.LogicalExpression) bool {
	encoded, err := json.Marshal(expression)
	return err != nil || strings.Contains(string(encoded), `{"$attribute":`)
}

func substituteLogical(comparison grammar.LogicalExpression, chosen selection) grammar.LogicalExpression {
	substituted := comparison
	substituted.Eq = substituteComparisonItems(comparison.Eq, chosen)
	substituted.Ne = substituteComparisonItems(comparison.Ne, chosen)
	substituted.Gt = substituteComparisonItems(comparison.Gt, chosen)
	substituted.Ge = substituteComparisonItems(comparison.Ge, chosen)
	substituted.Lt = substituteComparisonItems(comparison.Lt, chosen)
	substituted.Le = substituteComparisonItems(comparison.Le, chosen)
	substituted.Contains = substituteStringItems(comparison.Contains, chosen)
	substituted.StartsWith = substituteStringItems(comparison.StartsWith, chosen)
	substituted.EndsWith = substituteStringItems(comparison.EndsWith, chosen)
	substituted.Regex = substituteStringItems(comparison.Regex, chosen)
	if comparison.BoolCast != nil {
		value := substituteValue(*comparison.BoolCast, chosen)
		substituted.BoolCast = &value
	}
	return substituted
}

func substituteMatches(conditions []grammar.MatchExpression, chosen selection) []grammar.MatchExpression {
	substituted := make([]grammar.MatchExpression, 0, len(conditions))
	for _, condition := range conditions {
		copied := condition
		copied.Eq = substituteComparisonItems(condition.Eq, chosen)
		copied.Ne = substituteComparisonItems(condition.Ne, chosen)
		copied.Gt = substituteComparisonItems(condition.Gt, chosen)
		copied.Ge = substituteComparisonItems(condition.Ge, chosen)
		copied.Lt = substituteComparisonItems(condition.Lt, chosen)
		copied.Le = substituteComparisonItems(condition.Le, chosen)
		copied.Contains = substituteStringItems(condition.Contains, chosen)
		copied.StartsWith = substituteStringItems(condition.StartsWith, chosen)
		copied.EndsWith = substituteStringItems(condition.EndsWith, chosen)
		copied.Regex = substituteStringItems(condition.Regex, chosen)
		if len(condition.Match) > 0 {
			copied.Match = substituteMatches(condition.Match, chosen)
		}
		substituted = append(substituted, copied)
	}
	return substituted
}

// substituteComparisonItems replaces in-memory fields by typed literals. A
// literal that is compared directly with a literal of another type is cast to
// that type, as the SQL translator casts a stored value (section 3.7).
func substituteComparisonItems(items grammar.ComparisonItems, chosen selection) grammar.ComparisonItems {
	if len(items) != 2 {
		return items
	}
	left, leftDirect := substituteOperand(items[0], chosen)
	right, rightDirect := substituteOperand(items[1], chosen)
	switch {
	case leftDirect && rightDirect:
		right = alignKind(right, left.EffectiveTypeWithCast())
	case leftDirect && right.Field == nil:
		left = alignKind(left, right.EffectiveTypeWithCast())
	case rightDirect && left.Field == nil:
		right = alignKind(right, left.EffectiveTypeWithCast())
	}
	return grammar.ComparisonItems{left, right}
}

func substituteOperand(value grammar.Value, chosen selection) (grammar.Value, bool) {
	if value.Field != nil {
		if bound, ok := chosen[*value.Field]; ok {
			return typedLiteral(bound), true
		}
	}
	return substituteValue(value, chosen), false
}

func alignKind(literal grammar.Value, kind grammar.ComparisonKind) grammar.Value {
	if kind == grammar.KindUnknown || kind == grammar.KindField || kind == literal.EffectiveTypeWithCast() {
		return literal
	}
	return castTo(literal, kind)
}

func castTo(value grammar.Value, kind grammar.ComparisonKind) grammar.Value {
	switch kind {
	case grammar.KindNumber:
		return grammar.Value{NumCast: &value}
	case grammar.KindBool:
		return grammar.Value{BoolCast: &value}
	case grammar.KindDateTime:
		return grammar.Value{DateTimeCast: &value}
	case grammar.KindTime:
		return grammar.Value{TimeCast: &value}
	case grammar.KindHex:
		return grammar.Value{HexCast: &value}
	default:
		return grammar.Value{StrCast: &value}
	}
}

func substituteValue(value grammar.Value, chosen selection) grammar.Value {
	if value.Field != nil {
		if bound, ok := chosen[*value.Field]; ok {
			return typedLiteral(bound)
		}
		return value
	}
	substituted := value
	substituted.BoolCast = substituteChild(value.BoolCast, chosen)
	substituted.DateTimeCast = substituteChild(value.DateTimeCast, chosen)
	substituted.DayOfMonth = substituteChild(value.DayOfMonth, chosen)
	substituted.DayOfWeek = substituteChild(value.DayOfWeek, chosen)
	substituted.HexCast = substituteChild(value.HexCast, chosen)
	substituted.Month = substituteChild(value.Month, chosen)
	substituted.NumCast = substituteChild(value.NumCast, chosen)
	substituted.StrCast = substituteChild(value.StrCast, chosen)
	substituted.TimeCast = substituteChild(value.TimeCast, chosen)
	substituted.Year = substituteChild(value.Year, chosen)
	return substituted
}

func substituteChild(child *grammar.Value, chosen selection) *grammar.Value {
	if child == nil {
		return nil
	}
	substituted := substituteValue(*child, chosen)
	return &substituted
}

func substituteStringItems(items grammar.StringItems, chosen selection) grammar.StringItems {
	if len(items) == 0 {
		return items
	}
	substituted := make(grammar.StringItems, 0, len(items))
	for _, item := range items {
		substituted = append(substituted, substituteStringValue(item, chosen))
	}
	return substituted
}

func substituteStringValue(item grammar.StringValue, chosen selection) grammar.StringValue {
	if item.Field != nil {
		if bound, ok := chosen[*item.Field]; ok {
			text := grammar.StandardString(bound.lexical)
			return grammar.StringValue{StrVal: &text}
		}
		return item
	}
	if item.StrCast != nil {
		cast := substituteValue(*item.StrCast, chosen)
		return grammar.StringValue{StrCast: &cast}
	}
	return item
}

// typedLiteral types a scalar by the valueType of the element it comes from
// (section 3.7). Values that do not parse as their type stay strings.
func typedLiteral(bound match) grammar.Value {
	switch literalKind(bound.valueType) {
	case grammar.KindBool:
		if value, err := strconv.ParseBool(bound.lexical); err == nil {
			return grammar.Value{Boolean: &value}
		}
	case grammar.KindNumber:
		if value, err := strconv.ParseFloat(strings.TrimSpace(bound.lexical), 64); err == nil {
			return grammar.Value{NumVal: &value}
		}
	case grammar.KindDateTime:
		if value, ok := parsedLiteral("$dateTimeVal", bound.lexical); ok {
			return value
		}
	case grammar.KindTime:
		if value, ok := parsedLiteral("$timeVal", bound.lexical); ok {
			return value
		}
	}
	text := grammar.StandardString(bound.lexical)
	return grammar.Value{StrVal: &text}
}

func literalKind(valueType string) grammar.ComparisonKind {
	switch valueType {
	case "xs:boolean":
		return grammar.KindBool
	case "xs:decimal", "xs:integer", "xs:double", "xs:float", "xs:long", "xs:int", "xs:short", "xs:byte",
		"xs:nonNegativeInteger", "xs:positiveInteger", "xs:unsignedLong", "xs:unsignedInt",
		"xs:unsignedShort", "xs:unsignedByte", "xs:nonPositiveInteger", "xs:negativeInteger":
		return grammar.KindNumber
	case "xs:dateTime", "xs:date":
		return grammar.KindDateTime
	case "xs:time":
		return grammar.KindTime
	default:
		return grammar.KindString
	}
}

// parsedLiteral builds a temporal literal through the grammar's own parser,
// so it accepts exactly the lexical forms a query literal accepts.
func parsedLiteral(member string, lexical string) (grammar.Value, bool) {
	encoded, err := json.Marshal(map[string]string{member: lexical})
	if err != nil {
		return grammar.Value{}, false
	}
	var value grammar.Value
	if err := json.Unmarshal(encoded, &value); err != nil {
		return grammar.Value{}, false
	}
	return value, true
}
