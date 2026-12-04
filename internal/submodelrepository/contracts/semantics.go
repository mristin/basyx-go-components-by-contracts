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

// Package contracts checks the pre- and postconditions of delegated Operations
// and the invariants of Submodels.
//
// A contract is a Qualifier of an Operation whose value is an AAS Query
// Language LogicalExpression. Preconditions are checked before the invocation is
// delegated; postconditions after a successful delegation. Besides the roots
// $sm, $sme and $aas, contracts may read the operation variables ($ov) and, in
// postconditions, the values at invocation time ($old.).
//
// An invariant is a Qualifier of a Submodel whose value is a LogicalExpression
// over $sm and $sme. It is checked in the transaction of every write of the
// Submodel, which is rejected if an invariant would not hold afterwards.
package contracts

import "github.com/FriedJannik/aas-go-sdk/types"

const (
	// PreconditionSemanticID identifies a precondition qualifier.
	PreconditionSemanticID = "https://eclipse.dev/basyx/contracts/Precondition/1/0"
	// PostconditionSemanticID identifies a postcondition qualifier.
	PostconditionSemanticID = "https://eclipse.dev/basyx/contracts/Postcondition/1/0"
	// InvariantSemanticID identifies an invariant qualifier of a Submodel.
	InvariantSemanticID = "https://eclipse.dev/basyx/contracts/Invariant/1/0"
)

// Kind distinguishes preconditions, postconditions and invariants.
type Kind int

const (
	// Precondition is checked before delegation.
	Precondition Kind = iota
	// Postcondition is checked after a successful delegation.
	Postcondition
	// Invariant is checked in the transaction of every write of a Submodel.
	Invariant
)

// String returns "Precondition", "Postcondition" or "Invariant".
func (k Kind) String() string {
	switch k {
	case Postcondition:
		return "Postcondition"
	case Invariant:
		return "Invariant"
	default:
		return "Precondition"
	}
}

// TypePrefix is the prefix of the Qualifier/type of a contract of this kind.
// The rest of the type names the contract (section 2.1).
func (k Kind) TypePrefix() string {
	switch k {
	case Postcondition:
		return "Post_"
	case Invariant:
		return "Inv_"
	default:
		return "Pre_"
	}
}

// kindOfQualifier recognises a contract by the first key of its semantic ID.
func kindOfQualifier(qualifier types.IQualifier) (Kind, bool) {
	if qualifier == nil || qualifier.SemanticID() == nil {
		return 0, false
	}
	keys := qualifier.SemanticID().Keys()
	if len(keys) == 0 {
		return 0, false
	}
	switch keys[0].Value() {
	case PreconditionSemanticID:
		return Precondition, true
	case PostconditionSemanticID:
		return Postcondition, true
	case InvariantSemanticID:
		return Invariant, true
	default:
		return 0, false
	}
}

// HasContracts reports whether operation carries at least one pre- or postcondition.
func HasContracts(operation types.IOperation) bool {
	for _, qualifier := range operation.Qualifiers() {
		if kind, ok := kindOfQualifier(qualifier); ok && kind != Invariant {
			return true
		}
	}
	return false
}

func isInvariantQualifier(qualifier types.IQualifier) bool {
	kind, ok := kindOfQualifier(qualifier)
	return ok && kind == Invariant
}
