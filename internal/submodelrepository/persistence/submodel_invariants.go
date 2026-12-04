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

package persistence

import (
	"context"
	"database/sql"

	"github.com/eclipse-basyx/basyx-go-components/internal/common/conditional"
	"github.com/eclipse-basyx/basyx-go-components/internal/common/model/grammar"
	auth "github.com/eclipse-basyx/basyx-go-components/internal/common/security"
	"github.com/eclipse-basyx/basyx-go-components/internal/submodelrepository/contracts"
)

// registerInvariantCheck makes every transaction that changes a Submodel
// check its invariants before it commits (section 7.4 of DESIGN.md).
func (s *SubmodelDatabase) registerInvariantCheck() {
	conditional.RegisterCommitCheck(conditional.KindSubmodel, s.checkInvariants)
}

func (s *SubmodelDatabase) checkInvariants(ctx context.Context, tx *sql.Tx, submodelIDs []string) error {
	return contracts.CheckInvariants(ctx, tx, submodelIDs, s.mayReadSubmodelQualifiers)
}

// mayReadSubmodelQualifiers reports whether the caller may read the Submodel,
// and so its qualifiers, which access rules cannot hide on their own. Without
// a READ formula in ctx the answer is no.
func (s *SubmodelDatabase) mayReadSubmodelQualifiers(ctx context.Context, tx *sql.Tx, submodelID string) (bool, error) {
	shouldEnforce, err := shouldEnforceFormula(ctx, "SMREPO-INVARIANT-SHOULDENFORCE")
	if err != nil {
		return false, err
	}
	if !shouldEnforce {
		return true, nil
	}
	_, visible, err := s.checkSubmodelVisibilityInTx(auth.SelectFormulaForRight(ctx, grammar.RightsEnumREAD), tx, submodelID)
	return visible, err
}
