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

package grammar

import (
	"fmt"
	"strings"
)

const (
	// OperationVariableRoot is the field root of the operation variables in Operation contracts.
	OperationVariableRoot = "$ov"
	// OldFieldPrefix marks a postcondition field that reads the value at invocation time.
	OldFieldPrefix = "$old."
)

// IsContractOperand reports whether field is only valid in Operation contracts.
func IsContractOperand(field ModelStringPattern) bool {
	return strings.HasPrefix(string(field), OldFieldPrefix) || ModelFieldRoot(field) == OperationVariableRoot
}

// SplitOldField removes the $old. prefix of field and reports whether it was present.
func SplitOldField(field ModelStringPattern) (ModelStringPattern, bool) {
	inner, found := strings.CutPrefix(string(field), OldFieldPrefix)
	return ModelStringPattern(inner), found
}

// RejectContractOperands returns an error if expression uses an operand that
// is only valid in Operation contracts ($ov or $old.).
func RejectContractOperands(expression LogicalExpression) error {
	if field, found := FindLogicalExpressionField(expression, IsContractOperand); found {
		return fmt.Errorf("GRAMMAR-REJCONTRACT-OPERAND: field %q is only allowed in Operation contracts", field)
	}
	return nil
}

func rejectContractOperandsInQuery(query Query) error {
	if query.Condition != nil {
		if err := RejectContractOperands(*query.Condition); err != nil {
			return err
		}
	}
	for _, filter := range query.FilterConditions {
		if filter.Condition == nil {
			continue
		}
		if err := RejectContractOperands(*filter.Condition); err != nil {
			return err
		}
	}
	return nil
}

func rejectOptionalContractOperands(expression *LogicalExpression) error {
	if expression == nil {
		return nil
	}
	return RejectContractOperands(*expression)
}

// VisitLogicalExpressionFields calls visit for every model field of expression.
func VisitLogicalExpressionFields(expression LogicalExpression, visit func(ModelStringPattern)) {
	FindLogicalExpressionField(expression, func(field ModelStringPattern) bool {
		visit(field)
		return false
	})
}

// FindFieldToFieldComparison returns the fields of the first comparison of
// expression whose two operands both read a field accepted by isField. The
// SQL translation does not support comparisons between two stored fields.
func FindFieldToFieldComparison(expression LogicalExpression, isField func(ModelStringPattern) bool) (ModelStringPattern, ModelStringPattern, bool) {
	for _, child := range append(append([]LogicalExpression(nil), expression.And...), expression.Or...) {
		if left, right, found := FindFieldToFieldComparison(child, isField); found {
			return left, right, true
		}
	}
	if expression.Not != nil {
		if left, right, found := FindFieldToFieldComparison(*expression.Not, isField); found {
			return left, right, true
		}
	}
	for _, condition := range expression.Match {
		if left, right, found := findMatchFieldToFieldComparison(condition, isField); found {
			return left, right, true
		}
	}
	return findFieldToFieldOperands(
		[]ComparisonItems{expression.Eq, expression.Ne, expression.Gt, expression.Ge, expression.Lt, expression.Le},
		[]StringItems{expression.Contains, expression.StartsWith, expression.EndsWith, expression.Regex},
		isField,
	)
}

func findMatchFieldToFieldComparison(expression MatchExpression, isField func(ModelStringPattern) bool) (ModelStringPattern, ModelStringPattern, bool) {
	for _, condition := range expression.Match {
		if left, right, found := findMatchFieldToFieldComparison(condition, isField); found {
			return left, right, true
		}
	}
	return findFieldToFieldOperands(
		[]ComparisonItems{expression.Eq, expression.Ne, expression.Gt, expression.Ge, expression.Lt, expression.Le},
		[]StringItems{expression.Contains, expression.StartsWith, expression.EndsWith, expression.Regex},
		isField,
	)
}

func findFieldToFieldOperands(comparisonSets []ComparisonItems, stringSets []StringItems, isField func(ModelStringPattern) bool) (ModelStringPattern, ModelStringPattern, bool) {
	for _, items := range comparisonSets {
		if len(items) != 2 {
			continue
		}
		left, leftFound := findValueField(items[0], isField)
		right, rightFound := findValueField(items[1], isField)
		if leftFound && rightFound {
			return left, right, true
		}
	}
	for _, items := range stringSets {
		if len(items) != 2 {
			continue
		}
		left, leftFound := findStringValueField(items[0], isField)
		right, rightFound := findStringValueField(items[1], isField)
		if leftFound && rightFound {
			return left, right, true
		}
	}
	return "", "", false
}
