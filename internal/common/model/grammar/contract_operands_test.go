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
	"encoding/json"
	"testing"

	"github.com/doug-martin/goqu/v9"
	"github.com/stretchr/testify/require"
)

func TestModelStringPatternAcceptsContractOperands(t *testing.T) {
	for _, field := range []string{
		"$ov.quantity#value",
		"$ov#value",
		"$ov.recipe.items[].temp#value",
		"$ov.recipe#semanticId.keys[0].value",
		"$old.$sme.Batches[].status#value",
		"$old.$sme#value",
		"$old.$sm#idShort",
		"$old.$aas#assetInformation.assetType",
		"$old.$ov.recipeVersion#value",
	} {
		var pattern ModelStringPattern
		require.NoError(t, json.Unmarshal([]byte(`"`+field+`"`), &pattern), field)
	}
}

func TestModelStringPatternRejectsMalformedContractOperands(t *testing.T) {
	for _, field := range []string{
		"$ov.#value",
		"$old.$cd#id",
		"$old.$old.$sm#id",
		"$old.$smdesc#id",
		"$ov.x#id",
	} {
		var pattern ModelStringPattern
		require.Error(t, json.Unmarshal([]byte(`"`+field+`"`), &pattern), field)
	}
}

func TestQueryRejectsContractOperands(t *testing.T) {
	for _, body := range []string{
		`{"$condition":{"$eq":[{"$field":"$ov.x#value"},{"$strVal":"a"}]}}`,
		`{"$condition":{"$eq":[{"$field":"$old.$sm#idShort"},{"$strVal":"a"}]}}`,
		`{"$condition":{"$boolean":true},"$filters":[{"$fragment":"$sm#idShort","$condition":{"$eq":[{"$field":"$ov.x#value"},{"$strVal":"a"}]}}]}`,
	} {
		var query Query
		require.ErrorContains(t, json.Unmarshal([]byte(body), &query), "GRAMMAR-REJCONTRACT-OPERAND", body)
	}
}

func TestAccessRulesRejectContractOperands(t *testing.T) {
	var formula AccessRuleModelSchemaJSONAllAccessPermissionRulesDEFFORMULASElem
	err := json.Unmarshal([]byte(`{"name":"f","formula":{"$eq":[{"$field":"$ov.x#value"},{"$strVal":"a"}]}}`), &formula)
	require.ErrorContains(t, err, "GRAMMAR-REJCONTRACT-OPERAND")
}

func TestAASSubmodelCollectorRestrictsSubmodelHierarchy(t *testing.T) {
	expression := LogicalExpression{And: []LogicalExpression{
		{Eq: ComparisonItems{field("$aas#idShort"), strVal("Cell")}},
		{Eq: ComparisonItems{field("$sme.Capacity.MaxBatchSize#value"), strVal("500")}},
	}}
	collector := NewResolvedFieldPathCollectorForAASSubmodel("urn:example:sm:ProductionCell")
	whereExpression, _, err := expression.EvaluateToExpression(collector)
	require.NoError(t, err)

	sql, args, err := goqu.Dialect("postgres").From(goqu.T("aas")).Select(goqu.V(1)).Where(whereExpression).Prepared(true).ToSQL()
	require.NoError(t, err)
	require.Contains(t, sql, `"submodel"."submodel_identifier" = $`)
	require.Contains(t, args, "urn:example:sm:ProductionCell")
}
