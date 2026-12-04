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

	"github.com/FriedJannik/aas-go-sdk/jsonization"
	"github.com/FriedJannik/aas-go-sdk/stringification"
	"github.com/FriedJannik/aas-go-sdk/types"
)

// match is one scalar value that a field denotes (section 3.8.2).
type match struct {
	lexical   string
	valueType string
	positions map[string]int
}

// scope holds the in-memory objects that $ov and $old. fields read in one
// phase. The values of the operation variables are arbitrary submodel
// elements; $ov reads them as $sme reads the elements of a Submodel.
type scope struct {
	variables []types.ISubmodelElement
	old       *Snapshot
}

// cursor is a position reached while navigating an idShortPath. A nil element
// stands for a virtual root whose children are given explicitly.
type cursor struct {
	element   types.ISubmodelElement
	children  []types.ISubmodelElement
	positions map[string]int
}

func (c cursor) childList() []types.ISubmodelElement {
	if c.element == nil {
		return c.children
	}
	return childElements(c.element)
}

// resolve returns the matches of an in-memory field; an absent value yields no match.
func (s scope) resolve(o operand) []match {
	switch {
	case o.root == rootOV && !o.old:
		return elementMatches(o, rootCursors(o, s.variables))
	case s.old == nil:
		return nil
	case o.root == rootOV:
		return elementMatches(o, rootCursors(o, s.old.Variables))
	case o.root == rootSME:
		return elementMatches(o, s.old.elementCursors(o))
	case o.root == rootSM:
		return objectMatches(o, s.old.Submodel, nil)
	case o.root == rootAAS:
		return objectMatches(o, s.old.AAS, nil)
	default:
		return nil
	}
}

// rootCursors locates what a field reads below a list of root elements: every
// element at any depth without an idShortPath, else the elements on its path.
func rootCursors(o operand, roots []types.ISubmodelElement) []cursor {
	if len(o.path) == 0 {
		return descendantCursors(roots, o.rootLabel()+"#")
	}
	return navigate(o, cursor{children: roots}, 0)
}

// navigate follows o.path from start, beginning at token from.
func navigate(o operand, start cursor, from int) []cursor {
	cursors := []cursor{start}
	for index := from; index < len(o.path) && len(cursors) > 0; index++ {
		cursors = step(cursors, o.path[index], o.wildcardKey(index))
	}
	return cursors
}

func step(cursors []cursor, token pathToken, wildcardKey string) []cursor {
	next := make([]cursor, 0, len(cursors))
	for _, current := range cursors {
		next = append(next, stepFrom(current, token, wildcardKey)...)
	}
	return next
}

func stepFrom(current cursor, token pathToken, wildcardKey string) []cursor {
	var next []cursor
	switch {
	case token.wildcard:
		for position, item := range listItems(current.element) {
			next = append(next, cursor{element: item, positions: withPosition(current.positions, wildcardKey, position)})
		}
	case token.isIndex:
		if items := listItems(current.element); token.index < len(items) {
			next = append(next, cursor{element: items[token.index], positions: current.positions})
		}
	default:
		for _, child := range current.childList() {
			if idShortOf(child) == token.name {
				next = append(next, cursor{element: child, positions: current.positions})
			}
		}
	}
	return next
}

func listItems(element types.ISubmodelElement) []types.ISubmodelElement {
	if list, ok := element.(types.ISubmodelElementList); ok {
		return list.Value()
	}
	return nil
}

func withPosition(positions map[string]int, key string, position int) map[string]int {
	extended := make(map[string]int, len(positions)+1)
	maps.Copy(extended, positions)
	extended[key] = position
	return extended
}

// descendantCursors returns every element below the given roots, as $sme
// without an idShortPath denotes any element of the Submodel.
//
// Each element gets its traversal position under elementKey, so the fields
// without an idShortPath of one $match bind to the same element, as the SQL
// translation binds them to the same row.
func descendantCursors(roots []types.ISubmodelElement, elementKey string) []cursor {
	var cursors []cursor
	pending := append([]types.ISubmodelElement(nil), roots...)
	for len(pending) > 0 {
		element := pending[len(pending)-1]
		pending = pending[:len(pending)-1]
		cursors = append(cursors, cursor{element: element, positions: map[string]int{elementKey: len(cursors)}})
		pending = append(pending, childElements(element)...)
	}
	return cursors
}

func elementMatches(o operand, cursors []cursor) []match {
	var matches []match
	for _, current := range cursors {
		if current.element == nil {
			continue
		}
		matches = append(matches, valueAttributeMatches(o, current)...)
	}
	return matches
}

// valueAttributeMatches reads #value, #valueType and #language, which only
// Properties and MultiLanguageProperties have, as in the SQL translator; other
// attributes are read from the element's JSON form.
func valueAttributeMatches(o operand, current cursor) []match {
	attribute := renderTokens(o.attribute)
	switch typed := current.element.(type) {
	case types.IProperty:
		switch attribute {
		case "value":
			if typed.Value() == nil {
				return nil
			}
			return []match{{lexical: *typed.Value(), valueType: dataTypeName(typed.ValueType()), positions: current.positions}}
		case "valueType":
			return []match{{lexical: dataTypeName(typed.ValueType()), positions: current.positions}}
		}
	case types.IMultiLanguageProperty:
		if attribute == "value" || attribute == "language" {
			return langStringMatches(typed.Value(), attribute == "language", current.positions)
		}
	}
	if attribute == "value" || attribute == "valueType" || attribute == "language" {
		return nil
	}
	return objectMatches(o, current.element, current.positions)
}

func langStringMatches(texts []types.ILangStringTextType, language bool, positions map[string]int) []match {
	matches := make([]match, 0, len(texts))
	for _, text := range texts {
		lexical := text.Text()
		if language {
			lexical = text.Language()
		}
		matches = append(matches, match{lexical: lexical, positions: positions})
	}
	return matches
}

func dataTypeName(dataType types.DataTypeDefXSD) string {
	name, ok := stringification.DataTypeDefXSDToString(dataType)
	if !ok {
		return ""
	}
	return name
}

// objectMatches reads a non-value attribute (idShort, id, semanticId…,
// assetInformation…, submodels…) from the Part 1 JSON form of object, whose
// member names the attribute paths of the Query Language follow.
func objectMatches(o operand, object types.IClass, positions map[string]int) []match {
	if object == nil {
		return nil
	}
	jsonable, err := jsonization.ToJsonable(object)
	if err != nil {
		return nil
	}
	return jsonMatches(o, jsonable, 0, positions)
}

func jsonMatches(o operand, node any, from int, positions map[string]int) []match {
	if from == len(o.attribute) {
		if lexical, ok := scalarText(node); ok {
			return []match{{lexical: lexical, positions: positions}}
		}
		return nil
	}
	token := o.attribute[from]
	switch typed := node.(type) {
	case map[string]any:
		if token.isIndex || token.wildcard {
			return nil
		}
		child, present := typed[token.name]
		if !present {
			return nil
		}
		return jsonMatches(o, child, from+1, positions)
	case []any:
		return jsonArrayMatches(o, typed, from, positions)
	default:
		return nil
	}
}

func jsonArrayMatches(o operand, items []any, from int, positions map[string]int) []match {
	token := o.attribute[from]
	switch {
	case token.wildcard:
		var matches []match
		key := o.attributeWildcardKey(from)
		for position, item := range items {
			matches = append(matches, jsonMatches(o, item, from+1, withPosition(positions, key, position))...)
		}
		return matches
	case token.isIndex && token.index < len(items):
		return jsonMatches(o, items[token.index], from+1, positions)
	default:
		return nil
	}
}

func scalarText(node any) (string, bool) {
	switch typed := node.(type) {
	case string:
		return typed, true
	case bool, float64, int, int64:
		return fmt.Sprint(typed), true
	default:
		return "", false
	}
}
