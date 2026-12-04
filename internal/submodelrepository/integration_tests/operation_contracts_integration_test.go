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
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/doug-martin/goqu/v9"
	"github.com/eclipse-basyx/basyx-go-components/internal/common"
	"github.com/eclipse-basyx/basyx-go-components/internal/common/asyncjob"
	"github.com/stretchr/testify/require"
)

const (
	contractPrecondition  = "Precondition"
	contractPostcondition = "Postcondition"
	contractInvariant     = "Invariant"
	contractAssetType     = "WidgetA"
	delegateModeBuggy     = "buggy"
	delegateModeOmit      = "omit"
)

type delegateCall struct {
	submodelID string
	mode       string
	variables  map[string]map[string]any
}

type delegateBehaviour func(d *contractDelegate, call delegateCall) (int, any)

// contractDelegate implements the operations of DESIGN.md section 9.1. It
// writes the state they change back to the repository, correctly unless the
// test switches the submodel to a buggy mode.
type contractDelegate struct {
	repositoryURL string
	baseURL       string
	jobs          atomic.Int64
	mu            sync.Mutex
	modes         map[string]string
	gates         map[string]chan struct{}
	calls         map[string]int
}

func startContractDelegate(t *testing.T) *contractDelegate {
	t.Helper()
	d := &contractDelegate{
		repositoryURL: submodelRepositoryBaseURL,
		modes:         map[string]string{},
		gates:         map[string]chan struct{}{},
		calls:         map[string]int{},
	}
	mux := http.NewServeMux()
	for name, behaviour := range map[string]delegateBehaviour{
		"StartJob":        (*contractDelegate).startJob,
		"SetTargetSpeed":  (*contractDelegate).setTargetSpeed,
		"ReserveMaterial": (*contractDelegate).reserveMaterial,
		"NormalizeRecipe": (*contractDelegate).normalizeRecipe,
		"ReleaseBatch":    (*contractDelegate).releaseBatch,
		"ScaleRecipe":     (*contractDelegate).scaleRecipe,
		"HeatOven":        (*contractDelegate).heatOven,
		"Unavailable":     func(*contractDelegate, delegateCall) (int, any) { return http.StatusServiceUnavailable, nil },
		"Slow":            (*contractDelegate).slow,
	} {
		mux.HandleFunc("/contracts/"+name, d.handler(name, behaviour))
	}

	// #nosec G102 -- integration test listener must be reachable from repository container via host gateway mapping.
	listener, err := net.Listen("tcp", "0.0.0.0:0")
	require.NoError(t, err)
	server := &http.Server{Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(func() {
		_ = server.Close()
		_ = listener.Close()
	})
	d.baseURL = fmt.Sprintf("http://host.docker.internal:%d/contracts/", listener.Addr().(*net.TCPAddr).Port)
	return d
}

func (d *contractDelegate) handler(name string, behaviour delegateBehaviour) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var arguments []map[string]any
		if err := json.NewDecoder(r.Body).Decode(&arguments); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		call := delegateCall{submodelID: r.URL.Query().Get("sm"), variables: map[string]map[string]any{}}
		for _, argument := range arguments {
			if value, ok := argument["value"].(map[string]any); ok {
				call.variables[fmt.Sprint(value["idShort"])] = value
			}
		}
		d.mu.Lock()
		d.calls[call.submodelID+"/"+name]++
		call.mode = d.modes[call.submodelID]
		gate := d.gates[call.submodelID]
		d.mu.Unlock()
		if gate != nil {
			<-gate
		}
		status, body := behaviour(d, call)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		if body != nil {
			_ = json.NewEncoder(w).Encode(body)
		}
	}
}

func (d *contractDelegate) setMode(submodelID string, mode string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.modes[submodelID] = mode
}

func (d *contractDelegate) block(submodelID string) func() {
	gate := make(chan struct{})
	d.mu.Lock()
	d.gates[submodelID] = gate
	d.mu.Unlock()
	return func() {
		d.mu.Lock()
		delete(d.gates, submodelID)
		d.mu.Unlock()
		close(gate)
	}
}

func (d *contractDelegate) callCount(submodelID string, operation string) int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.calls[submodelID+"/"+operation]
}

func (d *contractDelegate) elementURL(submodelID string, idShortPath string) string {
	return d.repositoryURL + "/submodels/" + common.EncodeString(submodelID) + "/submodel-elements/" + url.PathEscape(idShortPath) + "/$value"
}

func (d *contractDelegate) writeValue(submodelID string, idShortPath string, value any) {
	_, _, _ = requestJSON(http.MethodPatch, d.elementURL(submodelID, idShortPath), value)
}

func (d *contractDelegate) readValue(submodelID string, idShortPath string) any {
	_, body, err := requestJSON(http.MethodGet, d.elementURL(submodelID, idShortPath), nil)
	if err != nil {
		return nil
	}
	var value any
	_ = json.Unmarshal(body, &value)
	return value
}

func scalarOf(variable map[string]any) string {
	return fmt.Sprint(variable["value"])
}

func numberOf(value any) float64 {
	number, _ := strconv.ParseFloat(fmt.Sprint(value), 64)
	return number
}

func propertyVariable(idShort string, valueType string, value string) map[string]any {
	return map[string]any{"value": map[string]any{"modelType": "Property", "idShort": idShort, "valueType": valueType, "value": value}}
}

func (d *contractDelegate) startJob(call delegateCall) (int, any) {
	d.writeValue(call.submodelID, "JobState.CurrentProduct", scalarOf(call.variables["productType"]))
	if call.mode == delegateModeOmit {
		return http.StatusOK, []any{}
	}
	prefix := "JOB-"
	if call.mode == delegateModeBuggy {
		prefix = "job-"
	}
	return http.StatusOK, []any{propertyVariable("jobId", "xs:string", prefix+strconv.FormatInt(d.jobs.Add(1), 10))}
}

func (d *contractDelegate) setTargetSpeed(call delegateCall) (int, any) {
	rpm := numberOf(scalarOf(call.variables["rpm"]))
	if call.mode == delegateModeBuggy {
		rpm /= 60
	}
	d.writeValue(call.submodelID, "Drive.TargetRpm", rpm)
	return http.StatusOK, []any{}
}

func (d *contractDelegate) reserveMaterial(call delegateCall) (int, any) {
	quantity := int(numberOf(scalarOf(call.variables["quantity"])))
	inventory, _ := d.readValue(call.submodelID, "Inventory").(map[string]any)
	available := int(numberOf(inventory["Available"]))
	reserved := int(numberOf(inventory["Reserved"]))
	d.writeValue(call.submodelID, "Inventory", map[string]any{"Available": available - quantity, "Reserved": reserved + quantity})
	remaining := available - quantity
	if call.mode == delegateModeBuggy {
		remaining = available + quantity
	}
	return http.StatusOK, []any{propertyVariable("remainingAvailable", "xs:int", strconv.Itoa(remaining))}
}

func (d *contractDelegate) normalizeRecipe(call delegateCall) (int, any) {
	version := int(numberOf(scalarOf(call.variables["recipeVersion"])))
	if call.mode == delegateModeBuggy {
		version--
	} else {
		version++
	}
	return http.StatusOK, map[string]any{"inoutputArguments": []any{propertyVariable("recipeVersion", "xs:int", strconv.Itoa(version))}}
}

func (d *contractDelegate) releaseBatch(call delegateCall) (int, any) {
	batchID := scalarOf(call.variables["batchId"])
	released := batchID
	if call.mode == delegateModeBuggy {
		batches, _ := d.readValue(call.submodelID, "Batches").(map[string]any)
		for otherID := range batches {
			if otherID != batchID {
				released = otherID
			}
		}
	}
	d.writeValue(call.submodelID, "Batches."+released, "released")
	return http.StatusOK, []any{}
}

func (d *contractDelegate) scaleRecipe(call delegateCall) (int, any) {
	recipe := call.variables["recipe"]
	for _, element := range recipe["value"].([]any) {
		steps, _ := element.(map[string]any)
		if steps["idShort"] != "steps" {
			continue
		}
		for index, step := range steps["value"].([]any) {
			temperature := step.(map[string]any)["value"].([]any)[0].(map[string]any)
			scaled := min(numberOf(temperature["value"])+10, 250)
			if call.mode == delegateModeBuggy && index == 0 {
				scaled = numberOf(temperature["value"]) - 10
			}
			temperature["value"] = strconv.FormatFloat(scaled, 'f', -1, 64)
		}
	}
	return http.StatusOK, map[string]any{"inoutputArguments": []any{map[string]any{"value": recipe}}}
}

func (d *contractDelegate) heatOven(delegateCall) (int, any) {
	return http.StatusOK, map[string]any{
		"executionState": "Completed",
		"success":        false,
		"messages":       []any{map[string]any{"messageType": "Error", "text": "over-temperature trip"}},
	}
}

func (d *contractDelegate) slow(delegateCall) (int, any) {
	time.Sleep(2 * time.Second)
	return http.StatusOK, []any{}
}

func field(name string) string   { return `{"$field":"` + name + `"}` }
func strVal(value string) string { return `{"$strVal":"` + value + `"}` }
func numVal(value float64) string {
	return `{"$numVal":` + strconv.FormatFloat(value, 'f', -1, 64) + `}`
}
func comparison(operator string, left string, right string) string {
	return `{"$` + operator + `":[` + left + `,` + right + `]}`
}
func matchOf(conditions ...string) string {
	return `{"$match":[` + strings.Join(conditions, ",") + `]}`
}
func notOf(expression string) string { return `{"$not":` + expression + `}` }

// contractTypePrefixes are the prefixes of the Qualifier/type of a contract per kind.
var contractTypePrefixes = map[string]string{contractPrecondition: "Pre_", contractPostcondition: "Post_", contractInvariant: "Inv_"}

// contractName is the Qualifier/type of the index-th contract of a kind.
func contractName(kind string, index int) string {
	return fmt.Sprintf("%sC%d", contractTypePrefixes[kind], index)
}

func contractQualifier(kind string, index int, expression string) map[string]any {
	return map[string]any{
		"type":      contractName(kind, index),
		"valueType": "xs:string",
		"value":     expression,
		"semanticId": map[string]any{"type": "ExternalReference", "keys": []any{
			map[string]any{"type": "GlobalReference", "value": "https://eclipse.dev/basyx/contracts/" + kind + "/1/0"},
		}},
	}
}

type contractOperation struct {
	name                       string
	inputs, outputs, inoutputs []any
	preconditions              []string
	postconditions             []string
}

func (o contractOperation) element(delegateURL string, submodelID string) map[string]any {
	qualifiers := []any{map[string]any{
		"type": "invocationDelegation", "valueType": "xs:string",
		"value": delegateURL + o.name + "?" + url.Values{"sm": {submodelID}}.Encode(),
	}}
	for index, expression := range o.preconditions {
		qualifiers = append(qualifiers, contractQualifier(contractPrecondition, index+1, expression))
	}
	for index, expression := range o.postconditions {
		qualifiers = append(qualifiers, contractQualifier(contractPostcondition, index+1, expression))
	}
	element := map[string]any{"modelType": "Operation", "idShort": o.name, "qualifiers": qualifiers}
	for key, variables := range map[string][]any{"inputVariables": o.inputs, "outputVariables": o.outputs, "inoutputVariables": o.inoutputs} {
		if len(variables) > 0 {
			element[key] = variables
		}
	}
	return element
}

const batchSemanticID = "urn:example:concept:Batch"

// batchItem models a batch as one Property: its idShort is the batch id, its
// value the status. Each $match over a batch thus reads one element, which the
// SQL translation correlates on one row.
func batchItem(id string, status string) map[string]any {
	item := propertyVariable(id, "xs:string", status)["value"].(map[string]any)
	item["semanticId"] = map[string]any{"type": "ExternalReference", "keys": []any{
		map[string]any{"type": "GlobalReference", "value": batchSemanticID},
	}}
	return item
}

func recipeValue(temperatures ...float64) map[string]any {
	steps := []any{}
	for _, temperature := range temperatures {
		steps = append(steps, map[string]any{"modelType": "SubmodelElementCollection", "value": []any{
			propertyVariable("temp", "xs:double", strconv.FormatFloat(temperature, 'f', -1, 64))["value"],
		}})
	}
	return map[string]any{"modelType": "SubmodelElementCollection", "idShort": "recipe", "value": []any{
		map[string]any{"modelType": "MultiLanguageProperty", "idShort": "title", "value": []any{map[string]any{"language": "en", "text": "Bread"}}},
		map[string]any{"modelType": "SubmodelElementList", "idShort": "steps", "typeValueListElement": "SubmodelElementCollection", "value": steps},
	}}
}

func cellCollection(idShort string, children ...any) map[string]any {
	return map[string]any{"modelType": "SubmodelElementCollection", "idShort": idShort, "value": children}
}

func stateElement(idShort string, valueType string, value string) any {
	return propertyVariable(idShort, valueType, value)["value"]
}

func productionCellState() []any {
	return []any{
		cellCollection("Capacity", stateElement("MaxBatchSize", "xs:int", "500")),
		cellCollection("Limits", stateElement("MaxRpm", "xs:double", "3000.0")),
		cellCollection("Drive", stateElement("TargetRpm", "xs:double", "0.0")),
		cellCollection("JobState", stateElement("CurrentProduct", "xs:string", "none")),
		cellCollection("Inventory", stateElement("Available", "xs:int", "120"), stateElement("Reserved", "xs:int", "30")),
		cellCollection("Oven", stateElement("MaxCelsius", "xs:double", "250"), stateElement("Setpoint", "xs:double", "0")),
		cellCollection("Batches", batchItem("B17", "ready"), batchItem("B18", "inProduction")),
	}
}

// batchesMatch holds if one batch element has the id idOperator batchId and the
// given status. With $and instead of $match, the id and the status could come
// from different batches.
func batchesMatch(prefix string, idOperator string, status string) string {
	return matchOf(
		comparison("eq", field(prefix+"$sme#semanticId.keys[0].value"), strVal(batchSemanticID)),
		comparison(idOperator, field(prefix+"$sme#idShort"), field("$ov.batchId#value")),
		comparison("eq", field(prefix+"$sme#value"), strVal(status)),
	)
}

func stepAboveMaximum() string {
	return notOf(comparison("gt", field("$ov.recipe.steps[].temp#value"), field("$sme.Oven.MaxCelsius#value")))
}

func neverAfterOldSetpoint() string {
	return comparison("eq", field("$old.$sme.Oven.Setpoint#value"), numVal(-1))
}

func productionCellOperations() []contractOperation {
	return []contractOperation{
		{
			name:    "StartJob",
			inputs:  []any{propertyVariable("productType", "xs:string", ""), propertyVariable("quantity", "xs:int", "0")},
			outputs: []any{propertyVariable("jobId", "xs:string", "")},
			preconditions: []string{
				comparison("eq", field("$ov.productType#value"), field("$aas#assetInformation.assetType")),
				comparison("gt", field("$ov.quantity#value"), numVal(0)),
				comparison("le", field("$ov.quantity#value"), field("$sme.Capacity.MaxBatchSize#value")),
			},
			postconditions: []string{
				`{"$starts-with":[` + field("$ov.jobId#value") + `,` + strVal("JOB-") + `]}`,
				comparison("eq", field("$sme.JobState.CurrentProduct#value"), field("$ov.productType#value")),
			},
		},
		{
			name:   "SetTargetSpeed",
			inputs: []any{propertyVariable("rpm", "xs:double", "0")},
			preconditions: []string{
				comparison("ge", field("$ov.rpm#value"), numVal(0)),
				comparison("le", field("$ov.rpm#value"), field("$sme.Limits.MaxRpm#value")),
			},
			postconditions: []string{comparison("eq", field("$sme.Drive.TargetRpm#value"), field("$ov.rpm#value"))},
		},
		{
			name:    "ReserveMaterial",
			inputs:  []any{propertyVariable("quantity", "xs:int", "0")},
			outputs: []any{propertyVariable("remainingAvailable", "xs:int", "0")},
			preconditions: []string{
				comparison("gt", field("$ov.quantity#value"), numVal(0)),
				comparison("le", field("$ov.quantity#value"), field("$sme.Inventory.Available#value")),
			},
			postconditions: []string{
				comparison("ge", field("$sme.Inventory.Reserved#value"), field("$old.$sme.Inventory.Reserved#value")),
				comparison("le", field("$ov.remainingAvailable#value"), field("$old.$sme.Inventory.Available#value")),
				comparison("ge", field("$ov.remainingAvailable#value"), numVal(0)),
			},
		},
		{
			name:           "NormalizeRecipe",
			inoutputs:      []any{propertyVariable("recipeVersion", "xs:int", "1")},
			preconditions:  []string{comparison("ge", field("$ov.recipeVersion#value"), numVal(1))},
			postconditions: []string{comparison("ge", field("$ov.recipeVersion#value"), field("$old.$ov.recipeVersion#value"))},
		},
		{
			name:          "ReleaseBatch",
			inputs:        []any{propertyVariable("batchId", "xs:string", "")},
			preconditions: []string{batchesMatch("", "eq", "ready")},
			postconditions: []string{
				batchesMatch("$old.", "eq", "ready"),
				batchesMatch("", "eq", "released"),
				notOf(batchesMatch("", "ne", "released")),
			},
		},
		{
			name:      "ScaleRecipe",
			inoutputs: []any{map[string]any{"value": recipeValue(100)}},
			preconditions: []string{
				stepAboveMaximum(),
				comparison("eq", field("$ov.recipe.title#language"), strVal("en")),
			},
			postconditions: []string{
				comparison("ge", field("$ov.recipe.steps[0].temp#value"), field("$old.$ov.recipe.steps[0].temp#value")),
				stepAboveMaximum(),
			},
		},
		{
			name:           "HeatOven",
			inputs:         []any{propertyVariable("targetCelsius", "xs:double", "0")},
			preconditions:  []string{comparison("le", field("$ov.targetCelsius#value"), numVal(250))},
			postconditions: []string{comparison("eq", field("$sme.Oven.Setpoint#value"), field("$ov.targetCelsius#value"))},
		},
		{name: "Unavailable", postconditions: []string{neverAfterOldSetpoint()}},
		{name: "Slow", postconditions: []string{neverAfterOldSetpoint()}},
	}
}

type contractFixture struct {
	t          *testing.T
	delegate   *contractDelegate
	submodelID string
	aasID      string
}

func newContractFixture(t *testing.T, delegate *contractDelegate) *contractFixture {
	t.Helper()
	suffix := strconv.FormatInt(time.Now().UnixNano(), 10)
	f := &contractFixture{t: t, delegate: delegate, submodelID: "urn:example:sm:ProductionCell:" + suffix}
	elements := productionCellState()
	for _, operation := range productionCellOperations() {
		elements = append(elements, operation.element(delegate.baseURL, f.submodelID))
	}
	f.requireStatus(http.MethodPost, submodelRepositoryBaseURL+"/submodels", map[string]any{
		"modelType": "Submodel", "id": f.submodelID, "idShort": "ProductionCell", "submodelElements": elements,
	}, http.StatusCreated)
	t.Cleanup(func() {
		_, _, _ = requestJSON(http.MethodDelete, submodelRepositoryBaseURL+"/submodels/"+common.EncodeString(f.submodelID), nil)
	})
	f.aasID = f.addShell("urn:example:aas:ProductionCell:" + suffix)
	return f
}

func (f *contractFixture) addShell(aasID string) string {
	f.t.Helper()
	f.requireStatus(http.MethodPost, submodelRepositoryAASBaseURL+"/shells", map[string]any{
		"modelType": "AssetAdministrationShell", "id": aasID, "idShort": "ProductionCellShell",
		"assetInformation": map[string]any{"assetKind": "Instance", "assetType": contractAssetType},
		"submodels":        []any{map[string]any{"type": "ModelReference", "keys": []any{map[string]any{"type": "Submodel", "value": f.submodelID}}}},
	}, http.StatusCreated)
	f.t.Cleanup(func() {
		_, _, _ = requestJSON(http.MethodDelete, submodelRepositoryAASBaseURL+"/shells/"+common.EncodeString(aasID), nil)
	})
	return aasID
}

func (f *contractFixture) requireStatus(method string, endpoint string, payload any, expected int) []byte {
	f.t.Helper()
	status, body, err := requestJSON(method, endpoint, payload)
	require.NoError(f.t, err)
	require.Equalf(f.t, expected, status, "%s %s: %s", method, endpoint, string(body))
	return body
}

func (f *contractFixture) operationURL(operation string) string {
	return submodelRepositoryBaseURL + "/submodels/" + common.EncodeString(f.submodelID) + "/submodel-elements/" + operation
}

func (f *contractFixture) shellOperationURL(operation string) string {
	return submodelRepositoryAASBaseURL + "/shells/" + common.EncodeString(f.aasID) + "/submodels/" + common.EncodeString(f.submodelID) + "/submodel-elements/" + operation
}

func (f *contractFixture) invoke(endpoint string, request map[string]any) (int, map[string]any) {
	f.t.Helper()
	status, body, err := requestJSON(http.MethodPost, endpoint, request)
	require.NoError(f.t, err)
	var payload map[string]any
	require.NoErrorf(f.t, json.Unmarshal(body, &payload), "body: %s", string(body))
	return status, payload
}

func (f *contractFixture) value(idShortPath string) any {
	return f.delegate.readValue(f.submodelID, idShortPath)
}

func invocation(inputs []any, inoutputs []any) map[string]any {
	request := map[string]any{"clientTimeoutDuration": "PT10S"}
	if inputs != nil {
		request["inputArguments"] = inputs
	}
	if inoutputs != nil {
		request["inoutputArguments"] = inoutputs
	}
	return request
}

func startJobRequest(productType string, quantity int) map[string]any {
	return invocation([]any{propertyVariable("productType", "xs:string", productType), propertyVariable("quantity", "xs:int", strconv.Itoa(quantity))}, nil)
}

func messagesOf(t *testing.T, payload map[string]any) []string {
	t.Helper()
	rawMessages, ok := payload["messages"].([]any)
	require.Truef(t, ok, "payload without messages: %v", payload)
	texts := make([]string, 0, len(rawMessages))
	for _, rawMessage := range rawMessages {
		texts = append(texts, fmt.Sprint(rawMessage.(map[string]any)["text"]))
	}
	return texts
}

func requireContractFailure(t *testing.T, status int, payload map[string]any, expectedStatus int, code string, indices ...int) {
	t.Helper()
	require.Equalf(t, expectedStatus, status, "payload: %v", payload)
	require.NotContains(t, payload, "outputArguments")
	texts := messagesOf(t, payload)
	require.Lenf(t, texts, len(indices), "messages: %v", texts)
	for position, index := range indices {
		require.Truef(t, strings.HasPrefix(texts[position], code+" "), "message %q lacks code %s", texts[position], code)
		require.Regexpf(t, fmt.Sprintf(` (Pre|Post)condition %d '(Pre|Post)_C%d' of Operation `, index, index), texts[position], "message %q", texts[position])
	}
}

func outputValue(t *testing.T, payload map[string]any, kind string, idShort string) any {
	t.Helper()
	variables, _ := payload[kind].([]any)
	for _, variable := range variables {
		value := variable.(map[string]any)["value"].(map[string]any)
		if value["idShort"] == idShort {
			return value["value"]
		}
	}
	t.Fatalf("no %s %q in %v", kind, idShort, payload)
	return nil
}

func requireCompleted(t *testing.T, status int, payload map[string]any) {
	t.Helper()
	require.Equalf(t, http.StatusOK, status, "payload: %v", payload)
	require.Equal(t, "Completed", payload["executionState"])
	require.Equal(t, true, payload["success"])
}

var noRedirectContractClient = &http.Client{
	Timeout:       15 * time.Second,
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

func (f *contractFixture) startAsync(endpoint string, request map[string]any) string {
	f.t.Helper()
	body, err := json.Marshal(request)
	require.NoError(f.t, err)
	return startDelegatedAsyncInvocation(f.t, noRedirectContractClient, endpoint, body)
}

func (f *contractFixture) asyncResult(statusLocation string) map[string]any {
	f.t.Helper()
	resultLocation := waitForDelegatedOperationResultLocation(f.t, noRedirectContractClient, statusLocation)
	// #nosec G704 -- resultLocation is issued by the fixed local repository endpoint.
	response, err := noRedirectContractClient.Get(resultLocation)
	require.NoError(f.t, err)
	defer func() { _ = response.Body.Close() }()
	body, err := io.ReadAll(response.Body)
	require.NoError(f.t, err)
	require.Equalf(f.t, http.StatusOK, response.StatusCode, "result: %s", string(body))
	var payload map[string]any
	require.NoError(f.t, json.Unmarshal(body, &payload))
	return payload
}

func requireAsyncContractFailure(t *testing.T, payload map[string]any, code string) {
	t.Helper()
	require.Equal(t, "Failed", payload["executionState"])
	require.Equal(t, false, payload["success"])
	texts := messagesOf(t, payload)
	require.NotEmpty(t, texts)
	require.Truef(t, strings.HasPrefix(texts[0], code+" "), "message %q lacks code %s", texts[0], code)
}

func contractTestDatabase(t *testing.T) *goqu.Database {
	t.Helper()
	db, err := common.NewDatabaseConnection(submodelRepositoryIntegrationTestDSN)
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	return goqu.New("postgres", db)
}

func snapshotRow(t *testing.T, db *goqu.Database, handleID string) (string, bool) {
	t.Helper()
	var snapshot string
	found, err := db.From("operation_contract_snapshot").
		Select(goqu.L("snapshot::text")).
		Where(goqu.C("handle_id").Eq(handleID)).
		ScanVal(&snapshot)
	require.NoError(t, err)
	return snapshot, found
}

func waitForSnapshotRow(t *testing.T, db *goqu.Database, handleID string) string {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if snapshot, found := snapshotRow(t, db, handleID); found {
			return snapshot
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatalf("no snapshot row for %s", handleID)
	return ""
}

func requireNoSnapshotRow(t *testing.T, db *goqu.Database, handleID string) {
	t.Helper()
	_, found := snapshotRow(t, db, handleID)
	require.False(t, found, "the snapshot row of %s still exists", handleID)
}

func TestOperationContracts(t *testing.T) {
	if os.Getenv("BASYX_EXTERNAL_COMPOSE") == "1" {
		t.Skip("delegation callback from container to ephemeral host listener is not reliable in external compose mode")
	}
	waitForServiceHealthy(t, submodelRepositoryAASBaseURL+"/health", 2*time.Minute)
	delegate := startContractDelegate(t)

	t.Run("happy paths", func(t *testing.T) { testContractHappyPaths(t, delegate) })
	t.Run("asynchronous snapshot", func(t *testing.T) { testContractAsyncSnapshot(t, delegate) })
	t.Run("structured operation variables", func(t *testing.T) { testContractStructuredVariables(t, delegate) })
	t.Run("precondition violations", func(t *testing.T) { testContractPreconditionViolations(t, delegate) })
	t.Run("ambiguous AAS", func(t *testing.T) { testContractAmbiguousShell(t, delegate) })
	t.Run("postcondition violations", func(t *testing.T) { testContractPostconditionViolations(t, delegate) })
	t.Run("world errors", func(t *testing.T) { testContractWorldErrors(t, delegate) })
	t.Run("contract defects", func(t *testing.T) { testContractDefects(t, delegate) })
	t.Run("query isolation", testContractQueryIsolation)
}

// T-H1, T-H2, T-H3, T-H5, T-H6, T-H8
func testContractHappyPaths(t *testing.T, delegate *contractDelegate) {
	f := newContractFixture(t, delegate)

	status, payload := f.invoke(f.operationURL("StartJob")+"/invoke", startJobRequest(contractAssetType, 100))
	requireCompleted(t, status, payload)
	require.True(t, strings.HasPrefix(fmt.Sprint(outputValue(t, payload, "outputArguments", "jobId")), "JOB-"))
	require.Equal(t, contractAssetType, f.value("JobState.CurrentProduct"))

	status, payload = f.invoke(f.operationURL("StartJob")+"/invoke/$value", map[string]any{"inputArguments": map[string]any{"productType": contractAssetType, "quantity": 5}})
	requireCompleted(t, status, payload)
	require.True(t, strings.HasPrefix(fmt.Sprint(payload["outputArguments"].(map[string]any)["jobId"]), "JOB-"))

	status, payload = f.invoke(f.shellOperationURL("StartJob")+"/invoke", startJobRequest(contractAssetType, 10))
	requireCompleted(t, status, payload)

	status, payload = f.invoke(f.operationURL("SetTargetSpeed")+"/invoke", invocation([]any{propertyVariable("rpm", "xs:double", "1500")}, nil))
	requireCompleted(t, status, payload)
	require.InDelta(t, 1500.0, numberOf(f.value("Drive.TargetRpm")), 1e-9)

	status, payload = f.invoke(f.operationURL("ReserveMaterial")+"/invoke", invocation([]any{propertyVariable("quantity", "xs:int", "20")}, nil))
	requireCompleted(t, status, payload)
	require.Equal(t, "100", outputValue(t, payload, "outputArguments", "remainingAvailable"))

	status, payload = f.invoke(f.operationURL("NormalizeRecipe")+"/invoke", invocation(nil, []any{propertyVariable("recipeVersion", "xs:int", "3")}))
	requireCompleted(t, status, payload)
	require.Equal(t, "4", outputValue(t, payload, "inoutputArguments", "recipeVersion"))

	status, payload = f.invoke(f.operationURL("ReleaseBatch")+"/invoke", invocation([]any{propertyVariable("batchId", "xs:string", "B17")}, nil))
	requireCompleted(t, status, payload)
	require.Equal(t, "released", f.value("Batches.B17"))
	require.Equal(t, "inProduction", f.value("Batches.B18"))
}

// T-H4, T-H8 (async), T-H7 is covered by TestDelegationOperation.
func testContractAsyncSnapshot(t *testing.T, delegate *contractDelegate) {
	f := newContractFixture(t, delegate)
	db := contractTestDatabase(t)

	release := delegate.block(f.submodelID)
	statusLocation := f.startAsync(f.operationURL("ReserveMaterial")+"/invoke-async", invocation([]any{propertyVariable("quantity", "xs:int", "20")}, nil))
	handleID := path.Base(statusLocation)
	snapshot := waitForSnapshotRow(t, db, handleID)
	release()
	require.Contains(t, snapshot, `"Available"`)
	require.Contains(t, snapshot, `"Reserved"`)

	payload := f.asyncResult(statusLocation)
	requireCompleted(t, http.StatusOK, payload)
	requireNoSnapshotRow(t, db, handleID)

	statusLocation = f.startAsync(f.operationURL("ReleaseBatch")+"/invoke-async", invocation([]any{propertyVariable("batchId", "xs:string", "B17")}, nil))
	requireCompleted(t, http.StatusOK, f.asyncResult(statusLocation))
	require.Equal(t, "released", f.value("Batches.B17"))
}

// T-H9
func testContractStructuredVariables(t *testing.T, delegate *contractDelegate) {
	f := newContractFixture(t, delegate)
	db := contractTestDatabase(t)

	status, payload := f.invoke(f.operationURL("ScaleRecipe")+"/invoke", invocation(nil, []any{map[string]any{"value": recipeValue(180, 245)}}))
	requireCompleted(t, status, payload)
	require.Contains(t, fmt.Sprint(payload["inoutputArguments"]), "190")

	release := delegate.block(f.submodelID)
	statusLocation := f.startAsync(f.operationURL("ScaleRecipe")+"/invoke-async", invocation(nil, []any{map[string]any{"value": recipeValue(180, 245)}}))
	snapshot := waitForSnapshotRow(t, db, path.Base(statusLocation))
	release()
	require.Contains(t, snapshot, `"operationVariables"`)
	require.Contains(t, snapshot, `"steps"`)
	requireCompleted(t, http.StatusOK, f.asyncResult(statusLocation))

	status, payload = f.invoke(f.operationURL("ScaleRecipe")+"/invoke", invocation(nil, []any{map[string]any{"value": recipeValue(180, 260)}}))
	requireContractFailure(t, status, payload, http.StatusBadRequest, "SMREPO-CONTRACT-PREVIOLATED", 1)

	delegate.setMode(f.submodelID, delegateModeBuggy)
	status, payload = f.invoke(f.operationURL("ScaleRecipe")+"/invoke", invocation(nil, []any{map[string]any{"value": recipeValue(180, 245)}}))
	requireContractFailure(t, status, payload, http.StatusInternalServerError, "SMREPO-CONTRACT-POSTVIOLATED", 1)
}

// T-P1 .. T-P5, T-P7
func testContractPreconditionViolations(t *testing.T, delegate *contractDelegate) {
	f := newContractFixture(t, delegate)
	startJob := f.operationURL("StartJob") + "/invoke"

	status, payload := f.invoke(startJob, startJobRequest("WidgetB", 10))
	requireContractFailure(t, status, payload, http.StatusBadRequest, "SMREPO-CONTRACT-PREVIOLATED", 1)

	status, payload = f.invoke(startJob, startJobRequest(contractAssetType, 501))
	requireContractFailure(t, status, payload, http.StatusBadRequest, "SMREPO-CONTRACT-PREVIOLATED", 3)

	status, payload = f.invoke(startJob, startJobRequest("WidgetB", 0))
	requireContractFailure(t, status, payload, http.StatusBadRequest, "SMREPO-CONTRACT-PREVIOLATED", 1, 2)

	for _, rpm := range []string{"-1", "3000.5"} {
		status, payload = f.invoke(f.operationURL("SetTargetSpeed")+"/invoke", invocation([]any{propertyVariable("rpm", "xs:double", rpm)}, nil))
		require.Equalf(t, http.StatusBadRequest, status, "rpm %s: %v", rpm, payload)
	}

	status, payload = f.invoke(startJob, invocation([]any{propertyVariable("productType", "xs:string", contractAssetType)}, nil))
	requireContractFailure(t, status, payload, http.StatusBadRequest, "SMREPO-CONTRACT-PREVIOLATED", 2, 3)

	status, payload = f.invoke(f.operationURL("StartJob")+"/invoke-async", startJobRequest("WidgetB", 10))
	requireContractFailure(t, status, payload, http.StatusBadRequest, "SMREPO-CONTRACT-PREVIOLATED", 1)

	status, payload = f.invoke(f.operationURL("ReleaseBatch")+"/invoke", invocation([]any{propertyVariable("batchId", "xs:string", "B18")}, nil))
	requireContractFailure(t, status, payload, http.StatusBadRequest, "SMREPO-CONTRACT-PREVIOLATED", 1)

	require.Zero(t, delegate.callCount(f.submodelID, "StartJob"))
	require.Zero(t, delegate.callCount(f.submodelID, "SetTargetSpeed"))
	require.Zero(t, delegate.callCount(f.submodelID, "ReleaseBatch"))
}

// T-P6
func testContractAmbiguousShell(t *testing.T, delegate *contractDelegate) {
	f := newContractFixture(t, delegate)
	f.addShell(f.aasID + ":second")

	status, payload := f.invoke(f.operationURL("StartJob")+"/invoke", startJobRequest(contractAssetType, 10))
	requireContractFailure(t, status, payload, http.StatusBadRequest, "SMREPO-CONTRACT-PREUNEVALUABLE", 1)
	require.Contains(t, messagesOf(t, payload)[0], "2 AAS reference the submodel")

	status, payload = f.invoke(f.shellOperationURL("StartJob")+"/invoke", startJobRequest(contractAssetType, 10))
	requireCompleted(t, status, payload)
}

// T-Q1 .. T-Q6
func testContractPostconditionViolations(t *testing.T, delegate *contractDelegate) {
	f := newContractFixture(t, delegate)
	db := contractTestDatabase(t)
	delegate.setMode(f.submodelID, delegateModeBuggy)

	status, payload := f.invoke(f.operationURL("StartJob")+"/invoke", startJobRequest(contractAssetType, 10))
	requireContractFailure(t, status, payload, http.StatusInternalServerError, "SMREPO-CONTRACT-POSTVIOLATED", 1)

	status, payload = f.invoke(f.operationURL("SetTargetSpeed")+"/invoke", invocation([]any{propertyVariable("rpm", "xs:double", "1500")}, nil))
	requireContractFailure(t, status, payload, http.StatusInternalServerError, "SMREPO-CONTRACT-POSTVIOLATED", 1)

	status, payload = f.invoke(f.operationURL("ReserveMaterial")+"/invoke", invocation([]any{propertyVariable("quantity", "xs:int", "20")}, nil))
	requireContractFailure(t, status, payload, http.StatusInternalServerError, "SMREPO-CONTRACT-POSTVIOLATED", 2)

	statusLocation := f.startAsync(f.operationURL("ReserveMaterial")+"/invoke-async", invocation([]any{propertyVariable("quantity", "xs:int", "20")}, nil))
	requireAsyncContractFailure(t, f.asyncResult(statusLocation), "SMREPO-CONTRACT-POSTVIOLATED")
	requireNoSnapshotRow(t, db, path.Base(statusLocation))

	status, payload = f.invoke(f.operationURL("NormalizeRecipe")+"/invoke", invocation(nil, []any{propertyVariable("recipeVersion", "xs:int", "3")}))
	requireContractFailure(t, status, payload, http.StatusInternalServerError, "SMREPO-CONTRACT-POSTVIOLATED", 1)

	status, payload = f.invoke(f.operationURL("ReleaseBatch")+"/invoke", invocation([]any{propertyVariable("batchId", "xs:string", "B17")}, nil))
	requireContractFailure(t, status, payload, http.StatusInternalServerError, "SMREPO-CONTRACT-POSTVIOLATED", 2, 3)

	delegate.setMode(f.submodelID, delegateModeOmit)
	status, payload = f.invoke(f.operationURL("StartJob")+"/invoke", startJobRequest(contractAssetType, 10))
	requireContractFailure(t, status, payload, http.StatusInternalServerError, "SMREPO-CONTRACT-POSTVIOLATED", 1)
}

// T-W1 .. T-W3
func testContractWorldErrors(t *testing.T, delegate *contractDelegate) {
	f := newContractFixture(t, delegate)
	db := contractTestDatabase(t)

	status, payload := f.invoke(f.operationURL("HeatOven")+"/invoke", invocation([]any{propertyVariable("targetCelsius", "xs:double", "240")}, nil))
	require.Equalf(t, http.StatusOK, status, "payload: %v", payload)
	require.Equal(t, false, payload["success"])
	require.Equal(t, []string{"over-temperature trip"}, messagesOf(t, payload))

	status, payload = f.invoke(f.operationURL("Unavailable")+"/invoke", invocation(nil, nil))
	require.Equalf(t, http.StatusBadGateway, status, "payload: %v", payload)
	require.NotContains(t, fmt.Sprint(payload), "SMREPO-CONTRACT")

	statusLocation := f.startAsync(f.operationURL("Unavailable")+"/invoke-async", invocation(nil, nil))
	result := f.asyncResult(statusLocation)
	require.Equal(t, "Failed", result["executionState"])
	require.NotContains(t, fmt.Sprint(result), "SMREPO-CONTRACT")
	requireNoSnapshotRow(t, db, path.Base(statusLocation))

	timeoutRequest := invocation(nil, nil)
	timeoutRequest["clientTimeoutDuration"] = "PT0.5S"
	statusLocation = f.startAsync(f.operationURL("Slow")+"/invoke-async", timeoutRequest)
	require.Equal(t, "Timeout", f.asyncResult(statusLocation)["executionState"])
	requireNoSnapshotRow(t, db, path.Base(statusLocation))
}

// corruptStoredContract bypasses the write validation: it renames an operator
// of the stored contract that contains marker to one the grammar does not know.
func corruptStoredContract(t *testing.T, db *goqu.Database, marker string) {
	t.Helper()
	_, err := db.Update("submodel_element_payload").
		Set(goqu.Record{"qualifiers_payload": goqu.L("replace(qualifiers_payload::text, ?, ?)::jsonb", "$strVal", "$unknownVal")}).
		Where(goqu.L("qualifiers_payload::text").Like("%" + marker + "%")).
		Executor().Exec()
	require.NoError(t, err)
	_, err = db.Update("qualifier").
		Set(goqu.Record{"value_text": goqu.L("replace(value_text, ?, ?)", "$strVal", "$unknownVal")}).
		Where(goqu.C("value_text").Like("%" + marker + "%")).
		Executor().Exec()
	require.NoError(t, err)
}

func withType(qualifier map[string]any, qualifierType string) map[string]any {
	qualifier["type"] = qualifierType
	return qualifier
}

func defectiveOperation(qualifier map[string]any) map[string]any {
	return map[string]any{
		"modelType": "Operation", "idShort": "Defective",
		"inputVariables": []any{propertyVariable("amount", "xs:int", "0")},
		"qualifiers":     []any{qualifier},
	}
}

// T-D1 .. T-D6
func testContractDefects(t *testing.T, delegate *contractDelegate) {
	f := newContractFixture(t, delegate)
	elementsURL := submodelRepositoryBaseURL + "/submodels/" + common.EncodeString(f.submodelID) + "/submodel-elements"
	notString := contractQualifier(contractPrecondition, 1, comparison("eq", field("$ov.amount#value"), numVal(1)))
	notString["valueType"] = "xs:int"
	notString["value"] = "1"

	for name, qualifier := range map[string]map[string]any{
		"invalid JSON":           contractQualifier(contractPrecondition, 1, `{"$eq":`),
		"old in precondition":    contractQualifier(contractPrecondition, 1, comparison("eq", field("$old.$sme.Drive.TargetRpm#value"), numVal(1))),
		"concept description":    contractQualifier(contractPrecondition, 1, comparison("eq", field("$cd#id"), strVal("x"))),
		"unknown variable":       contractQualifier(contractPrecondition, 1, comparison("eq", field("$ov.unknown#value"), numVal(1))),
		"contract not a string":  notString,
		"old unknown variable":   contractQualifier(contractPostcondition, 1, comparison("eq", field("$old.$ov.y#value"), numVal(1))),
		"type without prefix":    withType(contractQualifier(contractPrecondition, 1, comparison("eq", field("$ov.amount#value"), numVal(1))), "Precondition"),
		"prefix of another kind": withType(contractQualifier(contractPrecondition, 1, comparison("eq", field("$ov.amount#value"), numVal(1))), "Post_Amount"),
	} {
		body := f.requireStatus(http.MethodPost, elementsURL, defectiveOperation(qualifier), http.StatusBadRequest)
		require.Containsf(t, string(body), "SMREPO-CONTRACT-INVALID", "%s: %s", name, string(body))
	}

	duplicate := defectiveOperation(contractQualifier(contractPrecondition, 1, comparison("ge", field("$ov.amount#value"), numVal(0))))
	duplicate["qualifiers"] = append(duplicate["qualifiers"].([]any), contractQualifier(contractPrecondition, 1, comparison("le", field("$ov.amount#value"), numVal(9))))
	body := f.requireStatus(http.MethodPost, elementsURL, duplicate, http.StatusBadRequest)
	require.Containsf(t, string(body), "is not unique among the qualifiers of the element", "duplicate type: %s", string(body))

	unsupported := contractQualifier(contractPrecondition, 1, matchOf(
		comparison("eq", field("$sme.Inventory.Available#value"), numVal(1)),
		comparison("eq", field("$sme.Inventory.Reserved#value"), numVal(1)),
	))
	body = f.requireStatus(http.MethodPost, elementsURL, defectiveOperation(unsupported), http.StatusInternalServerError)
	require.Containsf(t, string(body), "SMREPO-CONTRACT-UNSUPPORTED", "match over several elements: %s", string(body))

	marker := "T-D5-" + strconv.FormatInt(time.Now().UnixNano(), 10)
	valid := defectiveOperation(contractQualifier(contractPrecondition, 1, comparison("eq", strVal(marker), strVal(marker))))
	valid["qualifiers"] = append(valid["qualifiers"].([]any), map[string]any{
		"type": "invocationDelegation", "valueType": "xs:string", "value": delegate.baseURL + "StartJob",
	})
	f.requireStatus(http.MethodPost, elementsURL, valid, http.StatusCreated)
	corruptStoredContract(t, contractTestDatabase(t), marker)

	status, payload := f.invoke(f.operationURL("Defective")+"/invoke", invocation([]any{propertyVariable("amount", "xs:int", "1")}, nil))
	require.Equalf(t, http.StatusInternalServerError, status, "payload: %v", payload)
	require.True(t, strings.HasPrefix(messagesOf(t, payload)[0], "SMREPO-CONTRACT-INVALID"))
}

// T-I1
func testContractQueryIsolation(t *testing.T) {
	status, body, err := requestJSON(http.MethodPost, submodelRepositoryBaseURL+"/query/submodels", map[string]any{
		"$condition": json.RawMessage(comparison("eq", field("$ov.x#value"), strVal("x"))),
	})
	require.NoError(t, err)
	require.Equalf(t, http.StatusBadRequest, status, "body: %s", string(body))
}

func startSnapshotJob(t *testing.T, manager *asyncjob.Manager, deadline time.Time) string {
	t.Helper()
	handleID, err := manager.Start(t.Context(), "owner", asyncjob.StartOptions{JobKind: "integration.contract-snapshot", ExecutionDeadline: deadline})
	require.NoError(t, err)
	require.NoError(t, manager.PutSnapshot(t.Context(), handleID, []byte(`{"elements":{}}`)))
	return handleID
}

func setExecutionState(t *testing.T, db *goqu.Database, handleID string, state string) {
	t.Helper()
	_, err := db.Update("async_job").
		Set(goqu.Record{"execution_state": state}).
		Where(goqu.C("handle_id").Eq(handleID)).
		Executor().Exec()
	require.NoError(t, err)
}

// T-R1 .. T-R4
func TestOperationContractSnapshotCleanup(t *testing.T) {
	sqlDB, err := common.NewDatabaseConnection(submodelRepositoryIntegrationTestDSN)
	require.NoError(t, err)
	t.Cleanup(func() { _ = sqlDB.Close() })
	db := goqu.New("postgres", sqlDB)
	manager, err := asyncjob.NewPostgresManager(t.Context(), sqlDB, "SMREPO-CONTRACT-SNAPSHOT-IT", time.Minute)
	require.NoError(t, err)
	future := time.Now().UTC().Add(time.Hour)

	abandoned := startSnapshotJob(t, manager, future)
	_, found := snapshotRow(t, db, abandoned)
	require.True(t, found)
	_, err = db.Update("async_job").
		Set(goqu.Record{"lease_expires_at": time.Now().UTC().Add(-time.Second)}).
		Where(goqu.C("handle_id").Eq(abandoned)).
		Executor().Exec()
	require.NoError(t, err)
	recovering, err := asyncjob.NewPostgresManager(t.Context(), sqlDB, "SMREPO-CONTRACT-SNAPSHOT-IT", time.Minute)
	require.NoError(t, err)
	record, found, err := recovering.GetForOwner(t.Context(), abandoned, "owner")
	require.NoError(t, err)
	require.True(t, found)
	require.Equal(t, "Failed", record.ExecutionState)
	requireNoSnapshotRow(t, db, abandoned)

	for _, state := range []string{"Completed", "Failed", "Timeout", "Canceled"} {
		handleID := startSnapshotJob(t, manager, future)
		setExecutionState(t, db, handleID, "Running")
		_, found = snapshotRow(t, db, handleID)
		require.True(t, found, "a lease renewal must keep the snapshot")
		setExecutionState(t, db, handleID, state)
		requireNoSnapshotRow(t, db, handleID)
		require.ErrorIs(t, manager.PutSnapshot(t.Context(), handleID, []byte(`{}`)), asyncjob.ErrSnapshotRejected)
		requireNoSnapshotRow(t, db, handleID)
	}

	deleted := startSnapshotJob(t, manager, future)
	_, err = db.Delete("async_job").Where(goqu.C("handle_id").Eq(deleted)).Executor().Exec()
	require.NoError(t, err)
	requireNoSnapshotRow(t, db, deleted)
}
