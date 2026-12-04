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
	"database/sql"
	"fmt"
	"strconv"

	"github.com/FriedJannik/aas-go-sdk/types"
	"github.com/doug-martin/goqu/v9"
	"github.com/eclipse-basyx/basyx-go-components/internal/common"
	"github.com/eclipse-basyx/basyx-go-components/internal/common/model/grammar"
	auth "github.com/eclipse-basyx/basyx-go-components/internal/common/security"
)

// RowQueryer runs one query that returns one row.
type RowQueryer interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// Target identifies what an invocation's contracts refer to (section 3.3).
type Target struct {
	SubmodelID string
	// AASID is the AAS that $aas refers to, or empty if there is none.
	AASID string
	// AASReason says why there is no AAS, if AASID is empty.
	AASReason string
}

// accessRules says whether the evaluation applies the caller's access rules.
type accessRules int

const (
	// callerAccessRules evaluates over the caller's view, as /query does
	// (pre- and postconditions, section 3.8.5).
	callerAccessRules accessRules = iota
	// noAccessRules evaluates over the whole Submodel (invariants, section 7.4).
	noAccessRules
)

// residual is a contract that still refers to the database after step 1.
type residual struct {
	contract   Contract
	expression grammar.LogicalExpression
	usesAAS    bool
}

// resolveAAS finds the single AAS that references the Submodel (section 3.3).
func resolveAAS(ctx context.Context, db RowQueryer, submodelID string) (Target, error) {
	target := Target{SubmodelID: submodelID}
	query, args, err := goqu.Dialect(common.Dialect).
		From(goqu.T("aas")).
		Join(goqu.T("aas_submodel_reference"), goqu.On(goqu.I("aas_submodel_reference.aas_id").Eq(goqu.I("aas.id")))).
		Join(goqu.T("aas_submodel_reference_key"), goqu.On(goqu.I("aas_submodel_reference_key.reference_id").Eq(goqu.I("aas_submodel_reference.id")))).
		Select(
			goqu.COUNT(goqu.DISTINCT(goqu.I("aas.id"))),
			goqu.MIN(goqu.I("aas.aas_id")),
		).
		Where(
			goqu.I("aas_submodel_reference_key.value").Eq(submodelID),
			goqu.I("aas_submodel_reference_key.type").Eq(int(types.KeyTypesSubmodel)),
			goqu.I("aas_submodel_reference.type").Eq(int(types.ReferenceTypesModelReference)),
		).
		Prepared(true).
		ToSQL()
	if err != nil {
		return target, fmt.Errorf("SMREPO-CONTRACT-RESOLVEAAS-BUILDQUERY %w", err)
	}
	var count int
	var aasID sql.NullString
	if err := db.QueryRowContext(ctx, query, args...).Scan(&count, &aasID); err != nil {
		return target, fmt.Errorf("SMREPO-CONTRACT-RESOLVEAAS-EXECQUERY %w", err)
	}
	switch count {
	case 0:
		target.AASReason = "no AAS references the submodel"
	case 1:
		target.AASID = aasID.String
	default:
		target.AASReason = fmt.Sprintf("%d AAS reference the submodel; invoke through /shells/{aasIdentifier}/…", count)
	}
	return target, nil
}

// evaluateResiduals evaluates all residual contracts of a phase in one SELECT
// with one boolean column per contract (section 3.8.5). access says whether
// the caller's access rules apply, as for /query.
func evaluateResiduals(ctx context.Context, db RowQueryer, target Target, residuals []residual, access accessRules) ([]bool, error) {
	columns := make([]any, 0, len(residuals))
	for index, item := range residuals {
		exists, err := residualExists(ctx, target, item, access)
		if err != nil {
			return nil, err
		}
		columns = append(columns, goqu.L("EXISTS ?", exists).As("contract_"+strconv.Itoa(index+1)))
	}
	query, args, err := goqu.Dialect(common.Dialect).Select(columns...).Prepared(true).ToSQL()
	if err != nil {
		return nil, fmt.Errorf("SMREPO-CONTRACT-EVALSQL-BUILDQUERY %w", err)
	}
	results := make([]bool, len(residuals))
	targets := make([]any, len(residuals))
	for index := range results {
		targets[index] = &results[index]
	}
	if err := db.QueryRowContext(ctx, query, args...).Scan(targets...); err != nil {
		return nil, fmt.Errorf("SMREPO-CONTRACT-EVALSQL-EXECQUERY %w", err)
	}
	return results, nil
}

// residualExists builds the subquery that holds if the residual holds for the
// invoked Submodel and, if it uses $aas, for the AAS of the invocation.
func residualExists(ctx context.Context, target Target, item residual, access accessRules) (*goqu.SelectDataset, error) {
	resource := auth.SemanticResourceSM
	dataset := goqu.Dialect(common.Dialect).From(goqu.T("submodel")).
		Select(goqu.L("1")).
		Where(goqu.I("submodel.submodel_identifier").Eq(target.SubmodelID))
	collector, err := grammar.NewResolvedFieldPathCollectorForRoot(grammar.CollectorRootSM)
	if err != nil {
		return nil, fmt.Errorf("SMREPO-CONTRACT-EVALSQL-COLLECTOR %w", err)
	}
	if item.usesAAS {
		resource = auth.SemanticResourceAAS
		dataset = goqu.Dialect(common.Dialect).From(goqu.T("aas")).
			Select(goqu.L("1")).
			Where(goqu.I("aas.aas_id").Eq(target.AASID))
		collector = grammar.NewResolvedFieldPathCollectorForAASSubmodel(target.SubmodelID)
	}
	expression := item.expression
	if access == noAccessRules {
		return whereExpression(dataset, collector, expression)
	}
	queryCtx, err := auth.WithAuthorizedQuery(ctx, resource, grammar.Query{Condition: &expression})
	if err != nil {
		return nil, fmt.Errorf("SMREPO-CONTRACT-EVALSQL-AUTHORIZE %w", err)
	}
	dataset, err = auth.AddFormulaQueryFromContext(queryCtx, dataset, collector)
	if err != nil {
		return nil, fmt.Errorf("SMREPO-CONTRACT-EVALSQL-TRANSLATE %w", err)
	}
	return dataset, nil
}

// whereExpression restricts dataset to the rows that satisfy expression,
// without any access rule.
func whereExpression(dataset *goqu.SelectDataset, collector *grammar.ResolvedFieldPathCollector, expression grammar.LogicalExpression) (*goqu.SelectDataset, error) {
	condition, _, err := expression.EvaluateToExpression(collector)
	if err != nil {
		return nil, fmt.Errorf("SMREPO-CONTRACT-EVALSQL-TRANSLATE %w", err)
	}
	return dataset.Where(condition), nil
}

func usesRoot(expression grammar.LogicalExpression, root string) bool {
	_, found := grammar.FindLogicalExpressionField(expression, func(field grammar.ModelStringPattern) bool {
		inner, _ := grammar.SplitOldField(field)
		return grammar.ModelFieldRoot(inner) == root
	})
	return found
}
