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
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/FriedJannik/aas-go-sdk/jsonization"
	"github.com/FriedJannik/aas-go-sdk/types"
	"github.com/eclipse-basyx/basyx-go-components/internal/common"
	gen "github.com/eclipse-basyx/basyx-go-components/internal/common/model"
	"github.com/eclipse-basyx/basyx-go-components/internal/common/model/grammar"
	"github.com/stretchr/testify/require"
)

func mustElement(t *testing.T, raw string) types.ISubmodelElement {
	t.Helper()
	var jsonable any
	require.NoError(t, json.Unmarshal([]byte(raw), &jsonable))
	element, err := jsonization.SubmodelElementFromJsonable(jsonable)
	require.NoError(t, err)
	return element
}

func property(t *testing.T, idShort string, valueType string, value string) types.ISubmodelElement {
	t.Helper()
	return mustElement(t, `{"modelType":"Property","idShort":"`+idShort+`","valueType":"`+valueType+`","value":"`+value+`"}`)
}

func variable(element types.ISubmodelElement) types.IOperationVariable {
	return types.NewOperationVariable(element)
}

func batches(t *testing.T, statuses ...string) types.ISubmodelElement {
	t.Helper()
	items := make([]string, 0, len(statuses))
	for index, status := range statuses {
		id := []string{"B-17", "B-18", "B-19"}[index]
		items = append(items, `{"modelType":"SubmodelElementCollection","value":[`+
			`{"modelType":"Property","idShort":"id","valueType":"xs:string","value":"`+id+`"},`+
			`{"modelType":"Property","idShort":"status","valueType":"xs:string","value":"`+status+`"}]}`)
	}
	return mustElement(t, `{"modelType":"SubmodelElementList","idShort":"Batches","typeValueListElement":"SubmodelElementCollection","value":[`+strings.Join(items, ",")+`]}`)
}

type operationSpec struct {
	inputs, outputs, inoutputs []types.ISubmodelElement
	qualifiers                 []types.IQualifier
}

func operationWith(t *testing.T, spec operationSpec) types.IOperation {
	t.Helper()
	operation := types.NewOperation()
	idShort := "StartJob"
	operation.SetIDShort(&idShort)
	toVariables := func(elements []types.ISubmodelElement) []types.IOperationVariable {
		variables := make([]types.IOperationVariable, 0, len(elements))
		for _, element := range elements {
			variables = append(variables, variable(element))
		}
		return variables
	}
	operation.SetInputVariables(toVariables(spec.inputs))
	operation.SetOutputVariables(toVariables(spec.outputs))
	operation.SetInoutputVariables(toVariables(spec.inoutputs))
	operation.SetQualifiers(spec.qualifiers)
	return operation
}

func contractQualifier(semanticID string, typ string, valueType types.DataTypeDefXSD, value string) types.IQualifier {
	qualifier := types.NewQualifier(typ, valueType)
	qualifier.SetValue(&value)
	if semanticID != "" {
		qualifier.SetSemanticID(types.NewReference(types.ReferenceTypesExternalReference, []types.IKey{types.NewKey(types.KeyTypesGlobalReference, semanticID)}))
	}
	return qualifier
}

var contractNames atomic.Int64

// uniqueName returns a contract type with the prefix of kind that no other
// qualifier of the tests has.
func uniqueName(kind Kind) string {
	return fmt.Sprintf("%sC%d", kind.TypePrefix(), contractNames.Add(1))
}

func pre(value string) types.IQualifier {
	return contractQualifier(PreconditionSemanticID, uniqueName(Precondition), types.DataTypeDefXSDString, value)
}

func post(value string) types.IQualifier {
	return contractQualifier(PostconditionSemanticID, uniqueName(Postcondition), types.DataTypeDefXSDString, value)
}

func mustContract(t *testing.T, kind Kind, source string) Contract {
	t.Helper()
	var expression grammar.LogicalExpression
	require.NoError(t, json.Unmarshal([]byte(source), &expression))
	return Contract{Kind: kind, Index: 1, Source: source, Expression: expression}
}

type reduced struct {
	violation *Violation
	decided   bool
	residual  string
}

func reduce(t *testing.T, contract Contract, phaseScope scope, limit int) reduced {
	t.Helper()
	item, violation, decided := reduceContract(newExpander(phaseScope, limit), grammar.DefaultSimplifyOptions(), Target{SubmodelID: "sm", AASID: "aas"}, contract)
	result := reduced{violation: violation, decided: decided}
	if !decided {
		encoded, err := json.Marshal(item.expression)
		require.NoError(t, err)
		result.residual = string(encoded)
	}
	return result
}

func requireHolds(t *testing.T, result reduced) {
	t.Helper()
	require.True(t, result.decided)
	require.Nil(t, result.violation)
}

func requireFalse(t *testing.T, result reduced) {
	t.Helper()
	require.True(t, result.decided)
	require.NotNil(t, result.violation)
	require.Empty(t, result.violation.Reason)
}

// T-U1
func TestParseRecognisesContractsBySemanticIDAndKeepsOrder(t *testing.T) {
	operation := operationWith(t, operationSpec{
		inputs: []types.ISubmodelElement{property(t, "quantity", "xs:int", "0")},
		qualifiers: []types.IQualifier{
			contractQualifier("", "Pre_NoSemanticID", types.DataTypeDefXSDString, `{"$boolean":false}`),
			pre(`{"$gt":[{"$field":"$ov.quantity#value"},{"$numVal":0}]}`),
			post(`{"$boolean":true}`),
			pre(`{"$boolean":true}`),
		},
	})
	set, err := Parse(operation)
	require.NoError(t, err)
	require.Len(t, set.Preconditions, 2)
	require.Len(t, set.Postconditions, 1)
	require.Equal(t, 1, set.Preconditions[0].Index)
	require.Contains(t, set.Preconditions[0].Source, "$ov.quantity")
	require.Equal(t, 2, set.Preconditions[1].Index)
	require.True(t, strings.HasPrefix(set.Preconditions[0].Name, "Pre_C"))
	require.Equal(t, "StartJob", set.OperationIDShort)
}

func TestParseRefusesContractTypesThatAreNotUnique(t *testing.T) {
	duplicate := func() types.IQualifier {
		return contractQualifier(PreconditionSemanticID, "Pre_Positive", types.DataTypeDefXSDString, `{"$boolean":true}`)
	}
	operation := operationWith(t, operationSpec{qualifiers: []types.IQualifier{duplicate(), post(`{"$boolean":true}`), duplicate()}})
	_, err := Parse(operation)
	var defect *DefectError
	require.True(t, errors.As(err, &defect), "%v", err)
	require.ErrorContains(t, err, "Precondition 1 'Pre_Positive' is invalid: type 'Pre_Positive' is not unique")
	require.ErrorContains(t, err, "Precondition 2 'Pre_Positive' is invalid")
	require.ErrorContains(t, ValidateElement(operation), "SMREPO-CONTRACT-INVALID")

	other := types.NewQualifier("Pre_Positive", types.DataTypeDefXSDString)
	operation = operationWith(t, operationSpec{qualifiers: []types.IQualifier{other, duplicate()}})
	_, err = Parse(operation)
	require.ErrorContains(t, err, "is not unique among the qualifiers of the element")
}

// T-U2, T-U6
func TestParseEnforcesRootsAndVisibility(t *testing.T) {
	spec := func(qualifier types.IQualifier) operationSpec {
		return operationSpec{
			inputs:     []types.ISubmodelElement{property(t, "in", "xs:int", "0")},
			outputs:    []types.ISubmodelElement{property(t, "out", "xs:int", "0")},
			inoutputs:  []types.ISubmodelElement{property(t, "both", "xs:int", "0")},
			qualifiers: []types.IQualifier{qualifier},
		}
	}
	cmp := func(field string) string {
		return `{"$eq":[{"$field":"` + field + `"},{"$numVal":1}]}`
	}
	cases := []struct {
		name      string
		qualifier types.IQualifier
		valid     bool
	}{
		{"pre input", pre(cmp("$ov.in#value")), true},
		{"pre inoutput", pre(cmp("$ov.both#value")), true},
		{"pre output", pre(cmp("$ov.out#value")), false},
		{"pre unknown", pre(cmp("$ov.unknown#value")), false},
		{"pre old", pre(cmp("$old.$sme.x#value")), false},
		{"pre cd", pre(`{"$eq":[{"$field":"$cd#id"},{"$strVal":"x"}]}`), false},
		{"pre sm sme aas", pre(`{"$and":[{"$eq":[{"$field":"$sm#idShort"},{"$strVal":"x"}]},{"$eq":[{"$field":"$aas#idShort"},{"$field":"$ov.in#value"}]},{"$eq":[{"$field":"$sme.a#value"},{"$numVal":1}]}]}`), true},
		{"post output", post(cmp("$ov.out#value")), true},
		{"post old output", post(cmp("$old.$ov.out#value")), false},
		{"post old inoutput", post(cmp("$old.$ov.both#value")), true},
		{"post old sme", post(cmp("$old.$sme.Batches[].status#value")), true},
		{"invalid json", pre(`{"$eq":`), false},
		{"not string", contractQualifier(PreconditionSemanticID, "Pre_NotString", types.DataTypeDefXSDInt, `{"$boolean":true}`), false},
		{"no prefix", contractQualifier(PreconditionSemanticID, "Precondition", types.DataTypeDefXSDString, `{"$boolean":true}`), false},
		{"prefix of another kind", contractQualifier(PreconditionSemanticID, "Post_Positive", types.DataTypeDefXSDString, `{"$boolean":true}`), false},
		{"prefix without name", contractQualifier(PreconditionSemanticID, "Pre_", types.DataTypeDefXSDString, `{"$boolean":true}`), false},
		{"attribute", pre(`{"$eq":[{"$attribute":{"CLAIM":"sub"}},{"$strVal":"x"}]}`), false},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			operation := operationWith(t, spec(testCase.qualifier))
			_, err := Parse(operation)
			if testCase.valid {
				require.NoError(t, err)
				require.NoError(t, ValidateElement(operation))
				return
			}
			require.Error(t, err)
			require.ErrorContains(t, ValidateElement(operation), "SMREPO-CONTRACT-INVALID")
		})
	}
}

// T-U3: section 3.8.3, first example.
func TestStepOneLeavesDatabaseFieldsAsResidual(t *testing.T) {
	phaseScope := scope{variables: []types.ISubmodelElement{property(t, "quantity", "xs:int", "100")}}
	contract := mustContract(t, Precondition, `{"$le":[{"$field":"$ov.quantity#value"},{"$field":"$sme.Capacity.MaxBatchSize#value"}]}`)

	result := reduce(t, contract, phaseScope, 100)

	require.False(t, result.decided)
	require.Contains(t, result.residual, `{"$numVal":100}`)
	require.Contains(t, result.residual, `$sme.Capacity.MaxBatchSize#value`)
}

func TestStepOneFoldsLiteralComparisons(t *testing.T) {
	phaseScope := scope{variables: []types.ISubmodelElement{property(t, "quantity", "xs:int", "100")}}
	requireHolds(t, reduce(t, mustContract(t, Precondition, `{"$gt":[{"$field":"$ov.quantity#value"},{"$numVal":0}]}`), phaseScope, 100))
	requireFalse(t, reduce(t, mustContract(t, Precondition, `{"$gt":[{"$field":"$ov.quantity#value"},{"$numVal":500}]}`), phaseScope, 100))
}

func TestStepOneTreatsMissingVariableAsEmptySet(t *testing.T) {
	contract := mustContract(t, Precondition, `{"$gt":[{"$field":"$ov.quantity#value"},{"$numVal":0}]}`)
	requireFalse(t, reduce(t, contract, scope{}, 100))

	negated := mustContract(t, Precondition, `{"$not":{"$gt":[{"$field":"$ov.quantity#value"},{"$numVal":0}]}}`)
	requireHolds(t, reduce(t, negated, scope{}, 100))
}

func oldBatchesScope(t *testing.T, batchID string, statuses ...string) scope {
	t.Helper()
	return scope{
		variables: []types.ISubmodelElement{property(t, "batchId", "xs:string", batchID)},
		old: &Snapshot{
			Elements:  map[string]types.ISubmodelElement{"Batches": batches(t, statuses...)},
			Variables: []types.ISubmodelElement{property(t, "batchId", "xs:string", batchID)},
		},
	}
}

// T-U3: the existential comparison over a list (section 3.8.3, second example).
func TestStepOneExpandsWildcardsExistentially(t *testing.T) {
	contract := mustContract(t, Postcondition, `{"$eq":[{"$field":"$old.$sme.Batches[].status#value"},{"$strVal":"released"}]}`)
	requireFalse(t, reduce(t, contract, oldBatchesScope(t, "B-17", "ready", "inProduction"), 100))
	requireHolds(t, reduce(t, contract, oldBatchesScope(t, "B-17", "ready", "released"), 100))

	none := mustContract(t, Postcondition, `{"$not":{"$ne":[{"$field":"$old.$sme.Batches[].status#value"},{"$strVal":"done"}]}}`)
	requireFalse(t, reduce(t, none, oldBatchesScope(t, "B-17", "done", "ready"), 100))
	requireHolds(t, reduce(t, none, oldBatchesScope(t, "B-17", "done", "done"), 100))
}

const releasedBatchWasReady = `{"$match":[
	{"$eq":[{"$field":"$old.$sme.Batches[].id#value"},{"$field":"$ov.batchId#value"}]},
	{"$eq":[{"$field":"$old.$sme.Batches[].status#value"},{"$strVal":"ready"}]}]}`

// T-U3: $match binds the same position in all its conditions.
func TestStepOneCorrelatesMatchPositions(t *testing.T) {
	contract := mustContract(t, Postcondition, releasedBatchWasReady)
	requireHolds(t, reduce(t, contract, oldBatchesScope(t, "B-17", "ready", "inProduction"), 100))
	requireFalse(t, reduce(t, contract, oldBatchesScope(t, "B-18", "ready", "inProduction"), 100))

	independent := mustContract(t, Postcondition, `{"$and":[
		{"$eq":[{"$field":"$old.$sme.Batches[].id#value"},{"$field":"$ov.batchId#value"}]},
		{"$eq":[{"$field":"$old.$sme.Batches[].status#value"},{"$strVal":"ready"}]}]}`)
	requireHolds(t, reduce(t, independent, oldBatchesScope(t, "B-18", "ready", "inProduction"), 100))
}

func TestParseRejectsMatchOverSeveralDatabaseElements(t *testing.T) {
	cmp := func(field string, value string) string {
		return `{"$eq":[{"$field":"` + field + `"},{"$strVal":"` + value + `"}]}`
	}
	match := func(conditions ...string) string {
		return `{"$match":[` + strings.Join(conditions, ",") + `]}`
	}
	cases := []struct {
		name       string
		expression string
		valid      bool
	}{
		{"sibling list items", match(cmp("$sme.Batches[].id#value", "B-17"), cmp("$sme.Batches[].status#value", "ready")), false},
		{"two named elements", match(cmp("$sme.A#value", "a"), cmp("$sme.B#value", "b")), false},
		{"nested in not", `{"$not":` + match(cmp("$sme.Batches[].id#value", "B-17"), cmp("$sme.Batches[].status#value", "ready")) + `}`, false},
		{"one element", match(cmp("$sme.Batches[]#value", "ready"), cmp("$sme.Batches[]#semanticId", "B-17")), true},
		{"old elements in memory", match(cmp("$old.$sme.Batches[].id#value", "B-17"), cmp("$old.$sme.Batches[].status#value", "ready")), true},
		{"and over elements", `{"$and":[` + cmp("$sme.Batches[].id#value", "B-17") + `,` + cmp("$sme.Batches[].status#value", "ready") + `]}`, true},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			kind := Precondition
			qualifier := pre(testCase.expression)
			if strings.Contains(testCase.expression, "$old.") {
				kind, qualifier = Postcondition, post(testCase.expression)
			}
			operation := operationWith(t, operationSpec{qualifiers: []types.IQualifier{qualifier}})
			_, err := Parse(operation)
			if testCase.valid {
				require.NoError(t, err)
				return
			}
			require.ErrorContains(t, err, "a $match over several Submodel Elements")
			require.ErrorContains(t, err, kind.String())
			require.True(t, IsUnsupportedOnly(err), "a server limitation, not a defect of the contract")
			validationErr := ValidateElement(operation)
			require.ErrorIs(t, validationErr, ErrUnsupportedContract)
			require.False(t, common.IsErrBadRequest(validationErr))
			response := DefectResponse(err, "op")
			require.Equal(t, http.StatusInternalServerError, response.Code)
			require.True(t, strings.HasPrefix(response.Body.(gen.Result).Messages[0].Text, "SMREPO-CONTRACT-UNSUPPORTED "))
		})
	}
}

func TestStepOneLeavesSingleElementMatchToTheDatabase(t *testing.T) {
	contract := mustContract(t, Precondition, `{"$match":[
		{"$eq":[{"$field":"$sme.Batches[].status#value"},{"$field":"$ov.status#value"}]},
		{"$eq":[{"$field":"$sme.Batches[].status#idShort"},{"$strVal":"status"}]}]}`)
	result := reduce(t, contract, scope{variables: []types.ISubmodelElement{property(t, "status", "xs:string", "ready")}}, 100)
	require.False(t, result.decided)
	require.Contains(t, result.residual, `"$match"`)
	require.Contains(t, result.residual, `{"$strVal":"ready"}`)
}

func TestStepOneReportsComparisonLimit(t *testing.T) {
	contract := mustContract(t, Postcondition, releasedBatchWasReady)
	result := reduce(t, contract, oldBatchesScope(t, "B-17", "ready", "inProduction", "done"), 2)
	require.True(t, result.decided)
	require.NotNil(t, result.violation)
	require.Contains(t, result.violation.Reason, "maxExpandedComparisons")
}

func TestStepOneReportsMissingAAS(t *testing.T) {
	contract := mustContract(t, Precondition, `{"$eq":[{"$field":"$aas#idShort"},{"$strVal":"x"}]}`)
	_, violation, decided := reduceContract(newExpander(scope{}, 10), grammar.DefaultSimplifyOptions(), Target{SubmodelID: "sm", AASReason: "no AAS references the submodel"}, contract)
	require.True(t, decided)
	require.Equal(t, "no AAS references the submodel", violation.Reason)
}

// T-U4
func TestAnchorsUseLongestWildcardFreePrefixAndMerge(t *testing.T) {
	contracts := []Contract{
		mustContract(t, Postcondition, `{"$eq":[{"$field":"$old.$sme.Batches[].status#value"},{"$field":"$old.$sme.Batches[0].id#value"}]}`),
		mustContract(t, Postcondition, `{"$eq":[{"$field":"$old.$sme.Inventory.Reserved#value"},{"$field":"$old.$sme.Inventory#idShort"}]}`),
		mustContract(t, Postcondition, `{"$eq":[{"$field":"$old.$sm#idShort"},{"$field":"$old.$ov.x#value"}]}`),
	}
	needed := anchorsOf(contracts)
	require.True(t, needed.submodel)
	require.False(t, needed.aas)
	require.False(t, needed.allElements)
	rendered := make([]string, 0, len(needed.elementPaths))
	for _, path := range needed.elementPaths {
		rendered = append(rendered, renderTokens(path))
	}
	require.ElementsMatch(t, []string{"Batches", "Inventory"}, rendered)

	all := anchorsOf([]Contract{mustContract(t, Postcondition, `{"$eq":[{"$field":"$old.$sme#value"},{"$strVal":"x"}]}`)})
	require.True(t, all.allElements)
	require.Empty(t, all.elementPaths)

	variablesOnly := anchorsOf([]Contract{mustContract(t, Postcondition, `{"$eq":[{"$field":"$old.$ov.x#value"},{"$strVal":"x"}]}`)})
	require.True(t, variablesOnly.variables)
	require.False(t, variablesOnly.isEmpty())
}

func recipeVariable(t *testing.T, temperatures ...string) types.ISubmodelElement {
	t.Helper()
	items := make([]string, 0, len(temperatures))
	for _, temperature := range temperatures {
		items = append(items, `{"modelType":"SubmodelElementCollection","value":[{"modelType":"Property","idShort":"temp","valueType":"xs:double","value":"`+temperature+`"}]}`)
	}
	return mustElement(t, `{"modelType":"SubmodelElementCollection","idShort":"recipe","value":[`+
		`{"modelType":"MultiLanguageProperty","idShort":"title","value":[{"language":"en","text":"Bread"},{"language":"de","text":"Brot"}]},`+
		`{"modelType":"SubmodelElementList","idShort":"items","typeValueListElement":"SubmodelElementCollection","value":[`+strings.Join(items, ",")+`]}]}`)
}

// Operation variables are arbitrary submodel elements; $ov navigates them as $sme navigates a Submodel.
func TestStepOneNavigatesStructuredOperationVariables(t *testing.T) {
	phaseScope := scope{variables: []types.ISubmodelElement{recipeVariable(t, "180", "220")}}

	requireHolds(t, reduce(t, mustContract(t, Precondition, `{"$gt":[{"$field":"$ov.recipe.items[].temp#value"},{"$numVal":200}]}`), phaseScope, 100))
	requireFalse(t, reduce(t, mustContract(t, Precondition, `{"$gt":[{"$field":"$ov.recipe.items[0].temp#value"},{"$numVal":200}]}`), phaseScope, 100))
	requireHolds(t, reduce(t, mustContract(t, Precondition, `{"$eq":[{"$field":"$ov.recipe.title#value"},{"$strVal":"Brot"}]}`), phaseScope, 100))
	requireHolds(t, reduce(t, mustContract(t, Precondition, `{"$eq":[{"$field":"$ov.recipe.title#language"},{"$strVal":"de"}]}`), phaseScope, 100))
	requireHolds(t, reduce(t, mustContract(t, Precondition, `{"$eq":[{"$field":"$ov#idShort"},{"$strVal":"temp"}]}`), phaseScope, 100))
	requireFalse(t, reduce(t, mustContract(t, Precondition, `{"$eq":[{"$field":"$ov.recipe#value"},{"$strVal":"x"}]}`), phaseScope, 100))
}

func TestOldOperationVariablesSurviveTheSnapshotRoundTrip(t *testing.T) {
	original := &Snapshot{Elements: map[string]types.ISubmodelElement{}, Variables: []types.ISubmodelElement{recipeVariable(t, "180", "220")}}
	encoded, err := original.Encode()
	require.NoError(t, err)
	require.Contains(t, string(encoded), `"operationVariables":[{`)
	decoded, err := DecodeSnapshot(encoded)
	require.NoError(t, err)

	contract := mustContract(t, Postcondition, `{"$match":[
		{"$eq":[{"$field":"$old.$ov.recipe.items[].temp#value"},{"$numVal":220}]},
		{"$ge":[{"$field":"$ov.recipe.items[].temp#value"},{"$field":"$old.$ov.recipe.items[].temp#value"}]}]}`)
	phaseScope := scope{variables: []types.ISubmodelElement{recipeVariable(t, "180", "230")}, old: decoded}
	requireHolds(t, reduce(t, contract, phaseScope, 100))
}

func TestSnapshotRoundTripResolvesTheSameMatches(t *testing.T) {
	original := &Snapshot{Elements: map[string]types.ISubmodelElement{"Batches": batches(t, "ready", "inProduction")}}
	encoded, err := original.Encode()
	require.NoError(t, err)
	decoded, err := DecodeSnapshot(encoded)
	require.NoError(t, err)

	o, err := parseOperand("$old.$sme.Batches[].status#value")
	require.NoError(t, err)
	before := scope{old: original}.resolve(o)
	after := scope{old: decoded}.resolve(o)
	require.Equal(t, before, after)
	require.Len(t, after, 2)
	require.Equal(t, "inProduction", after[1].lexical)
	require.Equal(t, map[string]int{"$old.$sme.Batches[]": 1}, after[1].positions)
}

func TestResolverReadsReferenceAttributes(t *testing.T) {
	element := mustElement(t, `{"modelType":"Property","idShort":"p","valueType":"xs:string","semanticId":{"type":"ExternalReference","keys":[{"type":"GlobalReference","value":"urn:sem"}]}}`)
	o, err := parseOperand("$ov.p#semanticId")
	require.NoError(t, err)
	matches := scope{variables: []types.ISubmodelElement{element}}.resolve(o)
	require.Len(t, matches, 1)
	require.Equal(t, "urn:sem", matches[0].lexical)
}

// T-U5
func TestTypedLiteralsFollowValueType(t *testing.T) {
	require.NotNil(t, typedLiteral(match{lexical: "true", valueType: "xs:boolean"}).Boolean)
	require.NotNil(t, typedLiteral(match{lexical: "3000.0", valueType: "xs:double"}).NumVal)
	require.NotNil(t, typedLiteral(match{lexical: "2024-05-01T10:00:00Z", valueType: "xs:dateTime"}).DateTimeVal)
	require.NotNil(t, typedLiteral(match{lexical: "10:00:00", valueType: "xs:time"}).TimeVal)
	require.NotNil(t, typedLiteral(match{lexical: "abc", valueType: "xs:int"}).StrVal)
	require.NotNil(t, typedLiteral(match{lexical: "x", valueType: ""}).StrVal)

	phaseScope := scope{variables: []types.ISubmodelElement{property(t, "code", "xs:string", "100")}}
	requireHolds(t, reduce(t, mustContract(t, Precondition, `{"$eq":[{"$field":"$ov.code#value"},{"$numVal":100}]}`), phaseScope, 10))
}

// T-U8
func TestResponsesMapOutcomesToStatusAndCodes(t *testing.T) {
	violated := Contract{Index: 2, Name: "Pre_Positive", Source: `{"$boolean":false}`}
	outcome := Outcome{Kind: Precondition, OperationIDShort: "StartJob", Violations: []Violation{{Contract: violated}, {Contract: Contract{Index: 3}, Reason: "no AAS references the submodel"}}}
	response := Response(outcome, "InvokeOperationSubmodelRepo")
	require.Equal(t, http.StatusBadRequest, response.Code)
	messages := response.Body.(gen.Result).Messages
	require.Len(t, messages, 2)
	require.Equal(t, "SMREPO-CONTRACT-PREVIOLATED Precondition 2 'Pre_Positive' of Operation 'StartJob' violated: {\"$boolean\":false}", messages[0].Text)
	require.True(t, strings.HasPrefix(messages[1].Text, "SMREPO-CONTRACT-PREUNEVALUABLE"))
	require.True(t, strings.HasPrefix(messages[0].CorrelationID, "SMREPO-400-"))

	outcome.Kind = Postcondition
	response = Response(outcome, "InvokeOperationSubmodelRepo")
	require.Equal(t, http.StatusInternalServerError, response.Code)
	require.True(t, strings.HasPrefix(response.Body.(gen.Result).Messages[0].Text, "SMREPO-CONTRACT-POSTVIOLATED"))

	require.Equal(t, http.StatusInternalServerError, DefectResponse(&DefectError{Index: 1, Reason: "x"}, "op").Code)
	require.Equal(t, http.StatusInternalServerError, SnapshotResponse(http.ErrHandlerTimeout, "op").Code)
}

func batchesSubmodel(t *testing.T) types.ISubmodel {
	t.Helper()
	var jsonable any
	require.NoError(t, json.Unmarshal([]byte(`{"modelType":"Submodel","id":"sm","submodelElements":[
		{"modelType":"SubmodelElementCollection","idShort":"Batches","value":[
			{"modelType":"Property","idShort":"B17","valueType":"xs:string","value":"ready"},
			{"modelType":"Property","idShort":"B18","valueType":"xs:string","value":"inProduction"}]}]}`), &jsonable))
	submodel, err := jsonization.SubmodelFromJsonable(jsonable)
	require.NoError(t, err)
	return submodel
}

// A $match over fields without an idShortPath binds them to the same element,
// as the SQL translation binds them to the same row.
func TestStepOneCorrelatesPathlessFieldsOfAMatchByElement(t *testing.T) {
	phaseScope := scope{old: &Snapshot{Submodel: batchesSubmodel(t), allElements: true}}
	readyBatch := func(operator string, batchID string) Contract {
		return mustContract(t, Postcondition, `{"`+operator+`":[
			{"$eq":[{"$field":"$old.$sme#idShort"},{"$strVal":"`+batchID+`"}]},
			{"$eq":[{"$field":"$old.$sme#value"},{"$strVal":"ready"}]}]}`)
	}

	requireHolds(t, reduce(t, readyBatch("$match", "B17"), phaseScope, 100))
	requireFalse(t, reduce(t, readyBatch("$match", "B18"), phaseScope, 100))
	requireHolds(t, reduce(t, readyBatch("$and", "B18"), phaseScope, 100))
}

func TestDefectsTakePrecedenceOverUnsupportedContracts(t *testing.T) {
	unsupported := pre(`{"$match":[{"$eq":[{"$field":"$sme.A#value"},{"$strVal":"a"}]},{"$eq":[{"$field":"$sme.B#value"},{"$strVal":"b"}]}]}`)
	operation := operationWith(t, operationSpec{qualifiers: []types.IQualifier{unsupported, pre(`{"$eq":`)}})
	err := ValidateElement(operation)
	require.True(t, common.IsErrBadRequest(err))
	require.ErrorContains(t, err, "SMREPO-CONTRACT-INVALID")
}
