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

package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/doug-martin/goqu/v9"
	"github.com/eclipse-basyx/basyx-go-components/internal/common"
	"github.com/stretchr/testify/require"
)

const invariantViolated = "SMREPO-INVARIANT-VIOLATED"

// The invariants of section 10.3 of DESIGN.md. The second one is "no batch is
// lost": $match has no $not, so a set of allowed statuses cannot be written.
var (
	reservedNotNegative = comparison("ge", field("$sme.Inventory.Reserved#value"), numVal(0))
	noBatchLost         = notOf(matchOf(
		comparison("eq", field("$sme#semanticId.keys[0].value"), strVal(batchSemanticID)),
		comparison("eq", field("$sme#value"), strVal("lost")),
	))
	oneValveClosed = `{"$or":[` + comparison("eq", field("$sme.Valve.ValveA#value"), strVal("closed")) + `,` +
		comparison("eq", field("$sme.Valve.ValveB#value"), strVal("closed")) + `]}`
)

type invariantFixture struct {
	t          *testing.T
	submodelID string
}

func invariantQualifiers(expressions ...string) []any {
	qualifiers := make([]any, 0, len(expressions))
	for index, expression := range expressions {
		qualifiers = append(qualifiers, contractQualifier(contractInvariant, index+1, expression))
	}
	return qualifiers
}

func invariantCellState(reserved string, batches ...any) []any {
	if batches == nil {
		batches = []any{}
	}
	return []any{
		cellCollection("Inventory", stateElement("Available", "xs:int", "120"), stateElement("Reserved", "xs:int", reserved)),
		cellCollection("Batches", batches...),
		cellCollection("Valve", stateElement("ValveA", "xs:string", "closed"), stateElement("ValveB", "xs:string", "closed")),
	}
}

func invariantSubmodel(submodelID string, qualifiers []any, elements []any) map[string]any {
	return map[string]any{
		"modelType": "Submodel", "id": submodelID, "idShort": "ProductionCell",
		"qualifiers": qualifiers, "submodelElements": elements,
	}
}

func newInvariantSubmodelID() string {
	return "urn:example:sm:ProductionCell:invariants:" + strconv.FormatInt(time.Now().UnixNano(), 10)
}

func newInvariantFixture(t *testing.T) *invariantFixture {
	t.Helper()
	f := &invariantFixture{t: t, submodelID: newInvariantSubmodelID()}
	f.cleanup()
	f.require(http.MethodPost, submodelRepositoryBaseURL+"/submodels", invariantSubmodel(f.submodelID,
		invariantQualifiers(reservedNotNegative, noBatchLost, oneValveClosed),
		invariantCellState("30", batchItem("B17", "ready"), batchItem("B18", "inProduction")),
	), http.StatusCreated)
	return f
}

func (f *invariantFixture) cleanup() {
	f.t.Cleanup(func() {
		_, _, _ = requestJSON(http.MethodDelete, f.submodelURL(), nil)
	})
}

func (f *invariantFixture) submodelURL() string {
	return submodelRepositoryBaseURL + "/submodels/" + common.EncodeString(f.submodelID)
}

func (f *invariantFixture) elementURL(idShortPath string) string {
	return f.submodelURL() + "/submodel-elements/" + url.PathEscape(idShortPath)
}

func (f *invariantFixture) require(method string, endpoint string, payload any, expected int) []byte {
	f.t.Helper()
	status, body, err := requestJSON(method, endpoint, payload)
	require.NoError(f.t, err)
	require.Equalf(f.t, expected, status, "%s %s: %s", method, endpoint, string(body))
	return body
}

func (f *invariantFixture) requireSuccess(method string, endpoint string, payload any) {
	f.t.Helper()
	status, body, err := requestJSON(method, endpoint, payload)
	require.NoError(f.t, err)
	require.Truef(f.t, status >= 200 && status < 300, "%s %s: %d %s", method, endpoint, status, string(body))
}

func (f *invariantFixture) value(idShortPath string) any {
	f.t.Helper()
	body := f.require(http.MethodGet, f.elementURL(idShortPath)+"/$value", nil, http.StatusOK)
	var value any
	require.NoError(f.t, json.Unmarshal(body, &value))
	return value
}

func (f *invariantFixture) reserved() float64 {
	inventory, _ := f.value("Inventory").(map[string]any)
	return numberOf(inventory["Reserved"])
}

// requireViolated asserts a 400 with one message per given invariant index.
func requireViolated(t *testing.T, body []byte, submodelID string, indices ...int) {
	t.Helper()
	var payload map[string]any
	require.NoErrorf(t, json.Unmarshal(body, &payload), "body: %s", string(body))
	texts := messagesOf(t, payload)
	require.Lenf(t, texts, len(indices), "messages: %v", texts)
	for position, index := range indices {
		require.Truef(t, strings.HasPrefix(texts[position], invariantViolated+" "), "message %q", texts[position])
		require.Containsf(t, texts[position], fmt.Sprintf("Invariant %d '%s' of Submodel '%s'", index, contractName(contractInvariant, index), submodelID), "message %q", texts[position])
	}
}

func TestSubmodelInvariants(t *testing.T) {
	t.Run("creation", testInvariantCreation)
	t.Run("write paths", testInvariantWritePaths)
	t.Run("changing invariants", testChangingInvariants)
	t.Run("repair", testInvariantRepair)
	t.Run("write skew", testInvariantWriteSkew)
	t.Run("defects", testInvariantDefects)
}

// T-V1, T-V2, T-V3
func testInvariantCreation(t *testing.T) {
	f := newInvariantFixture(t)
	require.Equal(t, float64(30), f.reserved())

	rejected := &invariantFixture{t: t, submodelID: newInvariantSubmodelID()}
	rejected.cleanup()
	body := rejected.require(http.MethodPost, submodelRepositoryBaseURL+"/submodels", invariantSubmodel(rejected.submodelID,
		invariantQualifiers(reservedNotNegative, noBatchLost), invariantCellState("-1", batchItem("B17", "ready")),
	), http.StatusBadRequest)
	requireViolated(t, body, rejected.submodelID, 1)
	rejected.require(http.MethodGet, rejected.submodelURL(), nil, http.StatusNotFound)

	body = rejected.require(http.MethodPut, rejected.submodelURL(), invariantSubmodel(rejected.submodelID,
		invariantQualifiers(reservedNotNegative, noBatchLost), invariantCellState("0", batchItem("B19", "lost")),
	), http.StatusBadRequest)
	requireViolated(t, body, rejected.submodelID, 2)
	rejected.require(http.MethodGet, rejected.submodelURL(), nil, http.StatusNotFound)

	body = rejected.require(http.MethodPost, submodelRepositoryBaseURL+"/submodels", invariantSubmodel(rejected.submodelID,
		invariantQualifiers(reservedNotNegative, noBatchLost), invariantCellState("-1", batchItem("B19", "lost")),
	), http.StatusBadRequest)
	requireViolated(t, body, rejected.submodelID, 1, 2)
	var payload map[string]any
	require.NoError(t, json.Unmarshal(body, &payload))
	require.True(t, strings.HasSuffix(messagesOf(t, payload)[0], "violated: "+reservedNotNegative), "the expression is disclosed without access rules")
}

// T-V4, T-V5, T-V13
func testInvariantWritePaths(t *testing.T) {
	f := newInvariantFixture(t)
	reservedProperty := func(value string) any { return stateElement("Reserved", "xs:int", value) }
	inventory := func(reserved string) any {
		return cellCollection("Inventory", stateElement("Available", "xs:int", "120"), stateElement("Reserved", "xs:int", reserved))
	}
	writes := []invariantWrite{
		{"PUT element", http.MethodPut, f.elementURL("Inventory.Reserved"), reservedProperty("31"), reservedProperty("-1")},
		{"PATCH element", http.MethodPatch, f.elementURL("Inventory.Reserved"), reservedProperty("32"), reservedProperty("-2")},
		{"PATCH element value", http.MethodPatch, f.elementURL("Inventory") + "/$value", map[string]any{"Available": 120, "Reserved": 33}, map[string]any{"Available": 120, "Reserved": -3}},
		{"PUT collection", http.MethodPut, f.elementURL("Inventory"), inventory("34"), inventory("-4")},
		{"POST element", http.MethodPost, f.elementURL("Batches"), batchItem("B20", "ready"), batchItem("B21", "lost")},
		{"PATCH submodel value", http.MethodPatch, f.submodelURL() + "/$value", map[string]any{"Inventory": map[string]any{"Available": 120, "Reserved": 35}}, map[string]any{"Inventory": map[string]any{"Available": 120, "Reserved": -5}}},
		{"PUT submodel", http.MethodPut, f.submodelURL(),
			invariantSubmodel(f.submodelID, invariantQualifiers(reservedNotNegative, noBatchLost, oneValveClosed), invariantCellState("36")),
			invariantSubmodel(f.submodelID, invariantQualifiers(reservedNotNegative, noBatchLost, oneValveClosed), invariantCellState("-6"))},
	}
	if os.Getenv("BASYX_EXTERNAL_COMPOSE") != "1" {
		writes = append(writes, invariantWrite{"PUT element through the AAS repository", http.MethodPut,
			f.shellElementURL("Inventory.Reserved"), reservedProperty("37"), reservedProperty("-7")})
	}
	for _, write := range writes {
		before := f.reserved()
		body := f.require(write.method, write.endpoint, write.invalid, http.StatusBadRequest)
		requireViolated(t, body, f.submodelID, firstViolatedIndex(write.name))
		require.Equalf(t, before, f.reserved(), "%s changed the state", write.name)

		f.requireSuccess(write.method, write.endpoint, write.valid)
	}

	body := f.require(http.MethodDelete, f.elementURL("Inventory.Reserved"), nil, http.StatusBadRequest)
	requireViolated(t, body, f.submodelID, 1)
	f.require(http.MethodGet, f.elementURL("Inventory.Reserved"), nil, http.StatusOK)
}

type invariantWrite struct {
	name           string
	method         string
	endpoint       string
	valid, invalid any
}

// shellElementURL addresses an element through the AAS Repository superpath
// of a new AAS that references the Submodel.
func (f *invariantFixture) shellElementURL(idShortPath string) string {
	f.t.Helper()
	shellID := (&contractFixture{t: f.t, submodelID: f.submodelID}).addShell(f.submodelID + ":shell")
	return submodelRepositoryAASBaseURL + "/shells/" + common.EncodeString(shellID) + "/submodels/" + common.EncodeString(f.submodelID) +
		"/submodel-elements/" + url.PathEscape(idShortPath)
}

func firstViolatedIndex(writeName string) int {
	if writeName == "POST element" {
		return 2
	}
	return 1
}

// T-V7, T-V8
func testChangingInvariants(t *testing.T) {
	f := newInvariantFixture(t)
	metadataURL := f.submodelURL() + "/$metadata"
	metadata := func(expressions ...string) map[string]any {
		return map[string]any{"modelType": "Submodel", "id": f.submodelID, "qualifiers": invariantQualifiers(expressions...)}
	}
	reservedAtMost := func(limit float64) string {
		return comparison("le", field("$sme.Inventory.Reserved#value"), numVal(limit))
	}

	body := f.require(http.MethodPatch, metadataURL, metadata(reservedNotNegative, noBatchLost, oneValveClosed, reservedAtMost(10)), http.StatusBadRequest)
	requireViolated(t, body, f.submodelID, 4)

	f.requireSuccess(http.MethodPatch, metadataURL, metadata(reservedNotNegative, noBatchLost, oneValveClosed, reservedAtMost(40)))
	f.require(http.MethodPatch, f.elementURL("Inventory")+"/$value", map[string]any{"Available": 120, "Reserved": 41}, http.StatusBadRequest)

	f.requireSuccess(http.MethodPatch, metadataURL, metadata(noBatchLost))
	f.requireSuccess(http.MethodPatch, f.elementURL("Inventory")+"/$value", map[string]any{"Available": 120, "Reserved": -1})
	require.Equal(t, float64(-1), f.reserved())
}

func storeReservedPastTheService(t *testing.T, db *goqu.Database, submodelID string, value int) {
	t.Helper()
	element := db.From("submodel_element").
		Join(goqu.T("submodel"), goqu.On(goqu.I("submodel.id").Eq(goqu.I("submodel_element.submodel_id")))).
		Select(goqu.I("submodel_element.id")).
		Where(goqu.I("submodel.submodel_identifier").Eq(submodelID), goqu.I("submodel_element.idshort_path").Eq("Inventory.Reserved"))
	result, err := db.Update("property_element").
		Set(goqu.Record{"value_text": strconv.Itoa(value), "value_num": value}).
		Where(goqu.C("id").In(element)).
		Executor().Exec()
	require.NoError(t, err)
	affected, err := result.RowsAffected()
	require.NoError(t, err)
	require.Equal(t, int64(1), affected)
}

// T-V9
func testInvariantRepair(t *testing.T) {
	f := newInvariantFixture(t)
	storeReservedPastTheService(t, contractTestDatabase(t), f.submodelID, -5)
	require.Equal(t, float64(-5), f.reserved(), "reads check nothing")

	body := f.require(http.MethodPatch, f.elementURL("Valve.ValveA")+"/$value", "open", http.StatusBadRequest)
	requireViolated(t, body, f.submodelID, 1)
	f.requireSuccess(http.MethodPatch, f.elementURL("Inventory")+"/$value", map[string]any{"Available": 120, "Reserved": 0})
	require.Equal(t, float64(0), f.reserved())
}

// T-V10
func testInvariantWriteSkew(t *testing.T) {
	f := newInvariantFixture(t)
	valves := f.elementURL("Valve") + "/$value"
	for round := 0; round < 20; round++ {
		f.requireSuccess(http.MethodPatch, valves, map[string]any{"ValveA": "closed", "ValveB": "closed"})
		statuses := make([]int, 2)
		var wg sync.WaitGroup
		for index, valve := range []string{"Valve.ValveA", "Valve.ValveB"} {
			wg.Add(1)
			go func() {
				defer wg.Done()
				status, _, err := requestJSON(http.MethodPatch, f.elementURL(valve)+"/$value", "open")
				require.NoError(t, err)
				statuses[index] = status
			}()
		}
		wg.Wait()
		require.ElementsMatchf(t, []int{http.StatusNoContent, http.StatusBadRequest}, statuses, "round %d", round)
		state, _ := f.value("Valve").(map[string]any)
		require.Containsf(t, []any{state["ValveA"], state["ValveB"]}, "closed", "round %d: %v", round, state)
	}
}

func corruptStoredInvariant(t *testing.T, db *goqu.Database, submodelID string) {
	t.Helper()
	submodel := db.From("submodel").Select(goqu.C("id")).Where(goqu.C("submodel_identifier").Eq(submodelID))
	_, err := db.Update("submodel_payload").
		Set(goqu.Record{"qualifiers_payload": goqu.L("replace(qualifiers_payload::text, ?, ?)::jsonb", "$numVal", "$unknownVal")}).
		Where(goqu.C("submodel_id").In(submodel)).
		Executor().Exec()
	require.NoError(t, err)
}

// T-V14, T-V15, T-V16 and the refusal of comparisons of two stored fields
func testInvariantDefects(t *testing.T) {
	notString := contractQualifier(contractInvariant, 1, reservedNotNegative)
	notString["valueType"] = "xs:int"
	notString["value"] = "1"
	one := func(qualifier map[string]any) []any { return []any{qualifier} }
	duplicate := invariantQualifiers(reservedNotNegative, noBatchLost)
	withType(duplicate[1].(map[string]any), contractName(contractInvariant, 1))
	for name, qualifiers := range map[string][]any{
		"$ov":                    one(contractQualifier(contractInvariant, 1, comparison("eq", field("$ov.x#value"), numVal(1)))),
		"$old.":                  one(contractQualifier(contractInvariant, 1, comparison("eq", field("$old.$sme.Inventory.Reserved#value"), numVal(1)))),
		"$aas":                   one(contractQualifier(contractInvariant, 1, comparison("eq", field("$aas#idShort"), strVal("x")))),
		"$cd":                    one(contractQualifier(contractInvariant, 1, comparison("eq", field("$cd#id"), strVal("x")))),
		"not a string":           one(notString),
		"invalid JSON":           one(contractQualifier(contractInvariant, 1, `{"$eq":`)),
		"prefix of another kind": one(withType(contractQualifier(contractInvariant, 1, reservedNotNegative), "Pre_Reserved")),
		"duplicate type":         duplicate,
		"on an element":          nil,
	} {
		submodelID := newInvariantSubmodelID()
		elements := invariantCellState("0")
		if qualifiers == nil {
			reserved := stateElement("Reserved", "xs:int", "0").(map[string]any)
			reserved["qualifiers"] = invariantQualifiers(reservedNotNegative)
			elements = []any{cellCollection("Inventory", reserved)}
		}
		status, body, err := requestJSON(http.MethodPost, submodelRepositoryBaseURL+"/submodels", invariantSubmodel(submodelID, qualifiers, elements))
		require.NoError(t, err)
		require.Equalf(t, http.StatusBadRequest, status, "%s: %s", name, string(body))
		require.Containsf(t, string(body), "SMREPO-CONTRACT-INVALID", "%s: %s", name, string(body))
	}

	for name, expression := range map[string]string{
		"$match over two elements": matchOf(
			comparison("eq", field("$sme.Inventory.Available#value"), numVal(1)),
			comparison("eq", field("$sme.Inventory.Reserved#value"), numVal(1)),
		),
		"comparison of two stored fields": comparison("le", field("$sme.Inventory.Reserved#value"), field("$sme.Inventory.Available#value")),
	} {
		f := &invariantFixture{t: t, submodelID: newInvariantSubmodelID()}
		f.cleanup()
		body := f.require(http.MethodPost, submodelRepositoryBaseURL+"/submodels", invariantSubmodel(f.submodelID, invariantQualifiers(expression), invariantCellState("0")), http.StatusInternalServerError)
		require.Containsf(t, string(body), "SMREPO-CONTRACT-UNSUPPORTED", "%s: %s", name, string(body))
		f.require(http.MethodGet, f.submodelURL(), nil, http.StatusNotFound)
	}

	f := newInvariantFixture(t)
	corruptStoredInvariant(t, contractTestDatabase(t), f.submodelID)
	body := f.require(http.MethodPatch, f.elementURL("Inventory")+"/$value", map[string]any{"Available": 1, "Reserved": 1}, http.StatusInternalServerError)
	require.Contains(t, string(body), "SMREPO-CONTRACT-INVALID")
	require.Equal(t, float64(30), f.reserved(), "the write is rolled back")
}
