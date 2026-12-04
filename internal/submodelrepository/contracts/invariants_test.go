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
	"encoding/json"
	"errors"
	"net/http"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/FriedJannik/aas-go-sdk/jsonization"
	"github.com/FriedJannik/aas-go-sdk/types"
	"github.com/eclipse-basyx/basyx-go-components/internal/common"
	gen "github.com/eclipse-basyx/basyx-go-components/internal/common/model"
	"github.com/eclipse-basyx/basyx-go-components/internal/common/model/grammar"
	auth "github.com/eclipse-basyx/basyx-go-components/internal/common/security"
	"github.com/stretchr/testify/require"
)

const (
	reservedNotNegative = `{"$ge":[{"$field":"$sme.Inventory.Reserved#value"},{"$numVal":0}]}`
	alwaysTrue          = `{"$boolean":true}`
	alwaysFalse         = `{"$boolean":false}`
)

func invariant(value string) types.IQualifier {
	return contractQualifier(InvariantSemanticID, uniqueName(Invariant), types.DataTypeDefXSDString, value)
}

func submodelWith(qualifiers []types.IQualifier, elements ...types.ISubmodelElement) types.ISubmodel {
	submodel := types.NewSubmodel("urn:example:sm:ProductionCell")
	submodel.SetQualifiers(qualifiers)
	submodel.SetSubmodelElements(elements)
	return submodel
}

func qualifiersPayload(t *testing.T, qualifiers ...types.IQualifier) []byte {
	t.Helper()
	jsonables := make([]any, 0, len(qualifiers))
	for _, qualifier := range qualifiers {
		jsonable, err := jsonization.ToJsonable(qualifier)
		require.NoError(t, err)
		jsonables = append(jsonables, jsonable)
	}
	payload, err := json.Marshal(jsonables)
	require.NoError(t, err)
	return payload
}

func TestParseInvariantsRecognisesBySemanticIDAndEnforcesRoots(t *testing.T) {
	invariants, err := ParseInvariants([]types.IQualifier{
		invariant(reservedNotNegative),
		contractQualifier("", "Inv_NoSemanticID", types.DataTypeDefXSDString, alwaysFalse),
		pre(alwaysFalse),
		invariant(`{"$eq":[{"$field":"$sm#idShort"},{"$strVal":"ProductionCell"}]}`),
	})
	require.NoError(t, err)
	require.Len(t, invariants, 2)
	require.Equal(t, Invariant, invariants[0].Kind)
	require.Equal(t, []int{1, 2}, []int{invariants[0].Index, invariants[1].Index})

	defective := map[string]types.IQualifier{
		"$ov":       invariant(`{"$eq":[{"$field":"$ov.x#value"},{"$numVal":1}]}`),
		"$old.":     invariant(`{"$eq":[{"$field":"$old.$sme.x#value"},{"$numVal":1}]}`),
		"$aas":      invariant(`{"$eq":[{"$field":"$aas#idShort"},{"$strVal":"a"}]}`),
		"$cd":       invariant(`{"$eq":[{"$field":"$cd#id"},{"$strVal":"a"}]}`),
		"valueType": contractQualifier(InvariantSemanticID, "Inv_NotString", types.DataTypeDefXSDInt, reservedNotNegative),
		"json":      invariant(`{"$eq":`),
		"prefix":    contractQualifier(InvariantSemanticID, "Pre_Reserved", types.DataTypeDefXSDString, reservedNotNegative),
	}
	for name, qualifier := range defective {
		_, err := ParseInvariants([]types.IQualifier{qualifier})
		var defect *DefectError
		require.True(t, errors.As(err, &defect), name)
		require.Equal(t, Invariant, defect.Kind, name)
	}
}

func TestValidateSubmodelInvariants(t *testing.T) {
	ctx := context.Background()
	require.NoError(t, ValidateSubmodelInvariants(ctx, submodelWith([]types.IQualifier{invariant(reservedNotNegative)})))

	err := ValidateSubmodelInvariants(ctx, submodelWith([]types.IQualifier{invariant(`{"$eq":[{"$field":"$ov.x#value"},{"$numVal":1}]}`)}))
	require.True(t, common.IsErrBadRequest(err))
	require.ErrorContains(t, err, "SMREPO-CONTRACT-INVALID")

	element := property(t, "Reserved", "xs:int", "1")
	element.SetQualifiers([]types.IQualifier{invariant(reservedNotNegative)})
	err = ValidateSubmodelInvariants(ctx, submodelWith(nil, mustElement(t, `{"modelType":"SubmodelElementCollection","idShort":"Inventory","value":[]}`), element))
	require.True(t, common.IsErrBadRequest(err))
	require.ErrorContains(t, err, "only allowed on Submodels")
	require.ErrorContains(t, ValidateElement(element), "only allowed on Submodels")

	err = ValidateSubmodelInvariants(ctx, submodelWith([]types.IQualifier{invariant(`{"$le":[{"$field":"$sme.Inventory.Reserved#value"},{"$field":"$sme.Inventory.Available#value"}]}`)}))
	require.True(t, common.IsInternalServerError(err))
	require.ErrorContains(t, err, "SMREPO-CONTRACT-UNSUPPORTED")
}

func TestFieldToFieldComparisonsOfStoredFieldsAreUnsupported(t *testing.T) {
	_, err := Parse(operationWith(t, operationSpec{
		inputs:     []types.ISubmodelElement{property(t, "quantity", "xs:int", "1")},
		qualifiers: []types.IQualifier{pre(`{"$le":[{"$field":"$sme.Inventory.Reserved#value"},{"$field":"$sme.Inventory.Available#value"}]}`)},
	}))
	require.True(t, IsUnsupportedOnly(err))

	_, err = Parse(operationWith(t, operationSpec{
		inputs:     []types.ISubmodelElement{property(t, "quantity", "xs:int", "1")},
		qualifiers: []types.IQualifier{pre(`{"$le":[{"$field":"$ov.quantity#value"},{"$field":"$sme.Inventory.Available#value"}]}`)},
	}))
	require.NoError(t, err)
}

func beginMockTx(t *testing.T) (*sql.Tx, sqlmock.Sqlmock) {
	t.Helper()
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	mock.ExpectBegin()
	tx, err := db.Begin()
	require.NoError(t, err)
	return tx, mock
}

const invariantLookupPattern = `SELECT "submodel"."submodel_identifier", "submodel_payload"."qualifiers_payload" FROM "submodel" INNER JOIN "submodel_payload" .* WHERE \(\("submodel"."submodel_identifier" IN \([$0-9, ]+\)\) AND "submodel_payload"."qualifiers_payload" @> \$\d+::jsonb\) ORDER BY "submodel"."submodel_identifier" ASC`

func TestCheckInvariantsLooksUpAllSubmodelsWithOneQuery(t *testing.T) {
	tx, mock := beginMockTx(t)
	mock.ExpectQuery(invariantLookupPattern).
		WithArgs("sm-a", "sm-b", sqlmock.AnyArg()).
		WillReturnRows(sqlmock.NewRows([]string{"submodel_identifier", "qualifiers_payload"}))

	require.NoError(t, CheckInvariants(context.Background(), tx, []string{"sm-a", "sm-b"}, nil))
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestCheckInvariantsEvaluatesWithoutAccessRulesAndReportsViolations(t *testing.T) {
	tx, mock := beginMockTx(t)
	payload := qualifiersPayload(t, invariant(alwaysTrue), invariant(reservedNotNegative), invariant(alwaysFalse))
	mock.ExpectQuery(invariantLookupPattern).
		WillReturnRows(sqlmock.NewRows([]string{"submodel_identifier", "qualifiers_payload"}).AddRow("sm-a", payload))
	mock.ExpectQuery(`^SELECT EXISTS \(SELECT 1 FROM "submodel" WHERE \(\("submodel"."submodel_identifier" = \$1\) AND EXISTS \(SELECT 1 FROM "submodel_element" .*"submodel_element"."idshort_path" = \$\d+\)+ AS "contract_1"$`).
		WithArgs("sm-a", sqlmock.AnyArg(), sqlmock.AnyArg(), sqlmock.AnyArg(), sqlmock.AnyArg(), sqlmock.AnyArg(),
			sqlmock.AnyArg(), sqlmock.AnyArg(), sqlmock.AnyArg(), sqlmock.AnyArg(), "Inventory.Reserved").
		WillReturnRows(sqlmock.NewRows([]string{"contract_1"}).AddRow(false))

	denyAll := false
	ctx := auth.WithQueryFilter(context.Background(), &auth.QueryFilter{Formula: &grammar.LogicalExpression{Boolean: &denyAll}})
	disclosed := map[string]bool{}
	err := CheckInvariants(ctx, tx, []string{"sm-a", "sm-b"}, func(_ context.Context, _ *sql.Tx, submodelID string) (bool, error) {
		disclosed[submodelID] = true
		return false, nil
	})

	var violation *InvariantViolationError
	require.True(t, errors.As(err, &violation), "%v", err)
	require.True(t, common.IsErrBadRequest(err))
	require.Equal(t, http.StatusBadRequest, violation.HTTPStatus())
	require.Equal(t, []string{
		"SMREPO-INVARIANT-VIOLATED Invariant 2 of Submodel 'sm-a' violated",
		"SMREPO-INVARIANT-VIOLATED Invariant 3 of Submodel 'sm-a' violated",
	}, violation.ErrorMessages())
	require.Equal(t, map[string]bool{"sm-a": true}, disclosed)
	require.NoError(t, mock.ExpectationsWereMet())

	response := gen.NewErrorResponse(err, http.StatusInternalServerError, "SMREPO", "PatchSubmodel", "Invariant")
	require.Equal(t, http.StatusBadRequest, response.Code)
	require.Len(t, response.Body.(gen.Result).Messages, 2)
}

func TestCheckInvariantsDisclosesExpressionsToReaders(t *testing.T) {
	tx, mock := beginMockTx(t)
	mock.ExpectQuery(invariantLookupPattern).
		WillReturnRows(sqlmock.NewRows([]string{"submodel_identifier", "qualifiers_payload"}).AddRow("sm-a", qualifiersPayload(t, contractQualifier(InvariantSemanticID, "Inv_Lost", types.DataTypeDefXSDString, alwaysFalse))))

	err := CheckInvariants(context.Background(), tx, []string{"sm-a"}, func(context.Context, *sql.Tx, string) (bool, error) { return true, nil })
	require.ErrorContains(t, err, "Invariant 1 'Inv_Lost' of Submodel 'sm-a' violated: "+alwaysFalse)
}

func TestCheckInvariantsRefusesDefectiveStoredInvariantsAsServerError(t *testing.T) {
	tx, mock := beginMockTx(t)
	mock.ExpectQuery(invariantLookupPattern).
		WillReturnRows(sqlmock.NewRows([]string{"submodel_identifier", "qualifiers_payload"}).AddRow("sm-a", qualifiersPayload(t, invariant(`{"$eq":`))))

	err := CheckInvariants(context.Background(), tx, []string{"sm-a"}, nil)
	require.True(t, common.IsInternalServerError(err))
	require.ErrorContains(t, err, "SMREPO-CONTRACT-INVALID")
}
