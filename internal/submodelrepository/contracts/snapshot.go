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
	"fmt"
	"slices"

	"github.com/FriedJannik/aas-go-sdk/jsonization"
	"github.com/FriedJannik/aas-go-sdk/types"
	"github.com/eclipse-basyx/basyx-go-components/internal/common"
)

// ElementReader reads the current state of a Submodel through the persistence layer.
type ElementReader interface {
	GetSubmodelByID(ctx context.Context, submodelIdentifier string, level string, metadataOnly bool, includeBlobValue bool) (types.ISubmodel, error)
	GetSubmodelElement(ctx context.Context, submodelID string, idShortOrPath string, includeBlobValue bool, level string) (types.ISubmodelElement, error)
}

// ShellReader reads an Asset Administration Shell through the persistence layer.
type ShellReader interface {
	GetAssetAdministrationShellByID(ctx context.Context, aasIdentifier string) (types.IAssetAdministrationShell, error)
}

// Snapshot holds the state at invocation time that $old. fields read
// (section 3.2): the Submodel's own attributes (with all its elements when a
// postcondition reads $old.$sme without a path), the anchor elements by
// idShortPath, the AAS, and the values of the input and inoutput variables
// of the request, which are arbitrary submodel elements.
type Snapshot struct {
	Submodel    types.ISubmodel
	Elements    map[string]types.ISubmodelElement
	AAS         types.IAssetAdministrationShell
	Variables   []types.ISubmodelElement
	allElements bool
}

type snapshotJSON struct {
	Submodel           map[string]any            `json:"submodel"`
	Elements           map[string]map[string]any `json:"elements"`
	AAS                map[string]any            `json:"aas"`
	OperationVariables []map[string]any          `json:"operationVariables"`
}

// anchors are the parts of the state that the $old. fields of postconditions read.
type anchors struct {
	submodel     bool
	allElements  bool
	aas          bool
	variables    bool
	elementPaths [][]pathToken
}

func (a anchors) isEmpty() bool {
	return !a.submodel && !a.allElements && !a.aas && !a.variables && len(a.elementPaths) == 0
}

// anchorsOf determines, for every $old. field, the longest prefix of its
// idShortPath without a wildcard, and merges anchors contained in others.
func anchorsOf(contracts []Contract) anchors {
	var result anchors
	var paths [][]pathToken
	for _, contract := range contracts {
		operands, _ := collectOperands(contract.Expression)
		for _, o := range operands {
			if !o.old {
				continue
			}
			switch o.root {
			case rootSM:
				result.submodel = true
			case rootAAS:
				result.aas = true
			case rootOV:
				result.variables = true
			case rootSME:
				anchor := wildcardFreePrefix(o.path)
				result.allElements = result.allElements || len(anchor) == 0
				paths = append(paths, anchor)
			}
		}
	}
	if !result.allElements {
		result.elementPaths = mergeAnchors(paths)
	}
	return result
}

func wildcardFreePrefix(path []pathToken) []pathToken {
	for index, token := range path {
		if token.wildcard {
			return path[:index]
		}
	}
	return path
}

func mergeAnchors(paths [][]pathToken) [][]pathToken {
	slices.SortFunc(paths, func(a, b []pathToken) int { return len(a) - len(b) })
	merged := make([][]pathToken, 0, len(paths))
	for _, path := range paths {
		if !slices.ContainsFunc(merged, func(kept []pathToken) bool { return hasTokenPrefix(path, kept) }) {
			merged = append(merged, path)
		}
	}
	return merged
}

func hasTokenPrefix(path []pathToken, prefix []pathToken) bool {
	return len(prefix) <= len(path) && slices.Equal(path[:len(prefix)], prefix)
}

// captureSnapshot reads every anchor with the caller's context. A missing
// anchor is left out, so its fields denote the empty set.
func captureSnapshot(ctx context.Context, elements ElementReader, shells ShellReader, target Target, needed anchors, variables []types.ISubmodelElement) (*Snapshot, error) {
	ctx = common.WithWriterPostgresReads(ctx)
	snapshot := &Snapshot{Elements: make(map[string]types.ISubmodelElement), allElements: needed.allElements}
	if needed.variables {
		snapshot.Variables = variables
	}
	if needed.submodel || needed.allElements {
		submodel, err := elements.GetSubmodelByID(ctx, target.SubmodelID, "deep", !needed.allElements, false)
		if err != nil && !isNotFound(err) {
			return nil, fmt.Errorf("SMREPO-CONTRACT-SNAPSHOT read Submodel: %w", err)
		}
		snapshot.Submodel = submodel
	}
	if err := captureElements(ctx, elements, target, needed.elementPaths, snapshot); err != nil {
		return nil, err
	}
	if needed.aas && target.AASID != "" && shells != nil {
		shell, err := shells.GetAssetAdministrationShellByID(ctx, target.AASID)
		if err != nil && !isNotFound(err) {
			return nil, fmt.Errorf("SMREPO-CONTRACT-SNAPSHOT read AAS: %w", err)
		}
		snapshot.AAS = shell
	}
	return snapshot, nil
}

func captureElements(ctx context.Context, elements ElementReader, target Target, paths [][]pathToken, snapshot *Snapshot) error {
	for _, path := range paths {
		idShortPath := renderTokens(path)
		element, err := elements.GetSubmodelElement(ctx, target.SubmodelID, idShortPath, false, "")
		if isNotFound(err) {
			continue
		}
		if err != nil {
			return fmt.Errorf("SMREPO-CONTRACT-SNAPSHOT read element %q: %w", idShortPath, err)
		}
		snapshot.Elements[idShortPath] = element
	}
	return nil
}

func isNotFound(err error) bool {
	return err != nil && (common.IsErrNotFound(err) || errors.Is(err, sql.ErrNoRows))
}

// elementCursors locates the snapshot elements an $old.$sme field starts from.
func (s *Snapshot) elementCursors(o operand) []cursor {
	if s.allElements && s.Submodel != nil {
		return rootCursors(o, s.Submodel.SubmodelElements())
	}
	var cursors []cursor
	for idShortPath, element := range s.Elements {
		anchor, err := tokenizePath(idShortPath)
		if err != nil || len(anchor) == 0 || !hasTokenPrefix(o.path, anchor) {
			continue
		}
		cursors = append(cursors, navigate(o, cursor{element: element}, len(anchor))...)
	}
	return cursors
}

// Encode serializes the snapshot as Part 1 JSON (section 6).
func (s *Snapshot) Encode() ([]byte, error) {
	encoded := snapshotJSON{Elements: make(map[string]map[string]any, len(s.Elements))}
	var err error
	if encoded.Submodel, err = optionalJsonable(s.Submodel); err != nil {
		return nil, err
	}
	if encoded.AAS, err = optionalJsonable(s.AAS); err != nil {
		return nil, err
	}
	for idShortPath, element := range s.Elements {
		if encoded.Elements[idShortPath], err = optionalJsonable(element); err != nil {
			return nil, err
		}
	}
	for _, variable := range s.Variables {
		jsonable, err := optionalJsonable(variable)
		if err != nil {
			return nil, err
		}
		encoded.OperationVariables = append(encoded.OperationVariables, jsonable)
	}
	return json.Marshal(encoded)
}

func optionalJsonable(instance types.IClass) (map[string]any, error) {
	if instance == nil {
		return nil, nil
	}
	jsonable, err := jsonization.ToJsonable(instance)
	if err != nil {
		return nil, fmt.Errorf("SMREPO-CONTRACT-SNAPSHOT serialize: %w", err)
	}
	return jsonable, nil
}

// DecodeSnapshot deserializes a snapshot written by Encode.
func DecodeSnapshot(data []byte) (*Snapshot, error) {
	var decoded snapshotJSON
	if err := json.Unmarshal(data, &decoded); err != nil {
		return nil, fmt.Errorf("SMREPO-CONTRACT-SNAPSHOT decode: %w", err)
	}
	snapshot := &Snapshot{Elements: make(map[string]types.ISubmodelElement, len(decoded.Elements))}
	if decoded.Submodel != nil {
		submodel, err := jsonization.SubmodelFromJsonable(decoded.Submodel)
		if err != nil {
			return nil, fmt.Errorf("SMREPO-CONTRACT-SNAPSHOT decode Submodel: %w", err)
		}
		snapshot.Submodel = submodel
		snapshot.allElements = len(submodel.SubmodelElements()) > 0
	}
	if decoded.AAS != nil {
		shell, err := jsonization.AssetAdministrationShellFromJsonable(decoded.AAS)
		if err != nil {
			return nil, fmt.Errorf("SMREPO-CONTRACT-SNAPSHOT decode AAS: %w", err)
		}
		snapshot.AAS = shell
	}
	for idShortPath, jsonable := range decoded.Elements {
		element, err := jsonization.SubmodelElementFromJsonable(jsonable)
		if err != nil {
			return nil, fmt.Errorf("SMREPO-CONTRACT-SNAPSHOT decode element %q: %w", idShortPath, err)
		}
		snapshot.Elements[idShortPath] = element
	}
	for index, jsonable := range decoded.OperationVariables {
		variable, err := jsonization.SubmodelElementFromJsonable(jsonable)
		if err != nil {
			return nil, fmt.Errorf("SMREPO-CONTRACT-SNAPSHOT decode operation variable %d: %w", index, err)
		}
		snapshot.Variables = append(snapshot.Variables, variable)
	}
	return snapshot, nil
}
