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
	"net/http"
	"strings"

	"github.com/FriedJannik/aas-go-sdk/jsonization"
	"github.com/FriedJannik/aas-go-sdk/types"
	"github.com/doug-martin/goqu/v9"
	"github.com/eclipse-basyx/basyx-go-components/internal/common"
)

// ParseInvariants reads and validates the invariants among the qualifiers of
// a Submodel (sections 7.2 and 7.3). Index is the 1-based position among the
// invariant qualifiers, defective ones included; Name is the Qualifier/type,
// disclosed like the expression (section 7.7).
func ParseInvariants(qualifiers []types.IQualifier) ([]Contract, error) {
	var invariants []Contract
	var defects []error
	parser := newContractParser(qualifiers, variableRoles{})
	index := 0
	for _, qualifier := range qualifiers {
		if !isInvariantQualifier(qualifier) {
			continue
		}
		index++
		invariant, err := parser.parse(qualifier, Invariant, index)
		if err != nil {
			defects = append(defects, err)
			continue
		}
		invariants = append(invariants, invariant)
	}
	return invariants, errors.Join(defects...)
}

// ValidateSubmodelInvariants refuses a Submodel whose invariants are defective
// (400) or not supported by this server (500), or one of whose elements
// declares an invariant (400). It is called before a Submodel is written
// (section 7.3).
func ValidateSubmodelInvariants(ctx context.Context, submodel types.ISubmodel) error {
	if submodel == nil || !Enabled(ctx) {
		return nil
	}
	_, err := ParseInvariants(submodel.Qualifiers())
	if IsUnsupportedOnly(err) {
		return common.NewInternalServerError(fmt.Sprintf("%s Submodel '%s': %v", ErrUnsupportedContract, submodel.ID(), err))
	}
	if err != nil {
		return common.NewErrBadRequest(fmt.Sprintf("SMREPO-CONTRACT-INVALID Submodel '%s': %v", submodel.ID(), err))
	}
	return walkElements(submodel.SubmodelElements(), rejectElementInvariant)
}

// rejectElementInvariant refuses an invariant qualifier on a Submodel element:
// silently ignoring it would let a model look protected when it is not.
func rejectElementInvariant(element types.ISubmodelElement) error {
	for _, qualifier := range element.Qualifiers() {
		if isInvariantQualifier(qualifier) {
			return common.NewErrBadRequest(fmt.Sprintf("SMREPO-CONTRACT-INVALID element '%s': invariants are only allowed on Submodels", idShortOf(element)))
		}
	}
	return nil
}

// Disclosure reports whether the caller may read the qualifiers of a
// Submodel, and thus the expressions of its invariants (section 7.7).
type Disclosure func(ctx context.Context, tx *sql.Tx, submodelID string) (bool, error)

// InvariantViolation is an invariant of a Submodel that does not hold.
type InvariantViolation struct {
	SubmodelID string
	Violation  Violation
	// Disclosed says whether the message may contain the expression.
	Disclosed bool
}

func (v InvariantViolation) message() string {
	if !v.Disclosed {
		return v.subject(label(Invariant, v.Violation.Contract.Index, "")) + v.outcome("")
	}
	return v.subject(v.Violation.Contract.Label()) + v.outcome(v.Violation.Contract.Source)
}

func (v InvariantViolation) subject(invariant string) string {
	return fmt.Sprintf("SMREPO-INVARIANT-VIOLATED %s of Submodel '%s'", invariant, v.SubmodelID)
}

// outcome says why the invariant does not hold, with source if it is not empty.
func (v InvariantViolation) outcome(source string) string {
	switch {
	case v.Violation.Reason != "":
		return " cannot be evaluated: " + v.Violation.Reason
	case source != "":
		return " violated: " + source
	default:
		return " violated"
	}
}

// InvariantViolationError rejects a write after which invariants would not
// hold. The client asked for a state that is not allowed, hence 400.
type InvariantViolationError struct {
	Violations []InvariantViolation
}

// ErrorMessages returns one message per violated invariant.
func (e *InvariantViolationError) ErrorMessages() []string {
	messages := make([]string, 0, len(e.Violations))
	for _, violation := range e.Violations {
		messages = append(messages, violation.message())
	}
	return messages
}

func (e *InvariantViolationError) Error() string {
	return "400 Bad Request: " + strings.Join(e.ErrorMessages(), "; ")
}

// HTTPStatus returns 400 Bad Request.
func (e *InvariantViolationError) HTTPStatus() int {
	return http.StatusBadRequest
}

// storedInvariants are the invariant qualifiers of a Submodel after a write.
type storedInvariants struct {
	submodelID string
	qualifiers []types.IQualifier
}

// CheckInvariants checks the invariants of the Submodels that tx changed, on
// the state after the write and without the caller's access rules (section
// 7.4). It returns an InvariantViolationError if one does not hold.
func CheckInvariants(ctx context.Context, tx *sql.Tx, submodelIDs []string, disclose Disclosure) error {
	if len(submodelIDs) == 0 || !Enabled(ctx) {
		return nil
	}
	stored, err := loadInvariants(ctx, tx, submodelIDs)
	if err != nil {
		return err
	}
	var violations []InvariantViolation
	for _, submodel := range stored {
		found, err := violatedInvariants(ctx, tx, submodel)
		if err != nil {
			return err
		}
		violations = append(violations, found...)
	}
	if len(violations) == 0 {
		return nil
	}
	if err := discloseViolations(ctx, tx, violations, disclose); err != nil {
		return err
	}
	return &InvariantViolationError{Violations: violations}
}

// loadInvariants reads the qualifiers of the given Submodels that declare at
// least one invariant, with one query, ordered by Submodel identifier.
func loadInvariants(ctx context.Context, tx *sql.Tx, submodelIDs []string) ([]storedInvariants, error) {
	containment, err := json.Marshal([]any{map[string]any{"semanticId": map[string]any{"keys": []any{map[string]any{"value": InvariantSemanticID}}}}})
	if err != nil {
		return nil, common.NewInternalServerError("SMREPO-INVARIANT-LOAD-CONTAINMENT " + err.Error())
	}
	query, args, err := goqu.Dialect(common.Dialect).
		From(goqu.T("submodel")).
		Join(goqu.T("submodel_payload"), goqu.On(goqu.I("submodel_payload.submodel_id").Eq(goqu.I("submodel.id")))).
		Select(goqu.I("submodel.submodel_identifier"), goqu.I("submodel_payload.qualifiers_payload")).
		Where(
			goqu.I("submodel.submodel_identifier").In(submodelIDs),
			goqu.L("? @> ?::jsonb", goqu.I("submodel_payload.qualifiers_payload"), string(containment)),
		).
		Order(goqu.I("submodel.submodel_identifier").Asc()).
		Prepared(true).
		ToSQL()
	if err != nil {
		return nil, common.NewInternalServerError("SMREPO-INVARIANT-LOAD-BUILDQUERY " + err.Error())
	}
	rows, err := tx.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, common.NewInternalServerError("SMREPO-INVARIANT-LOAD-EXECQUERY " + err.Error())
	}
	defer func() { _ = rows.Close() }()
	var stored []storedInvariants
	for rows.Next() {
		item, err := scanInvariants(rows)
		if err != nil {
			return nil, err
		}
		stored = append(stored, item)
	}
	if err := rows.Err(); err != nil {
		return nil, common.NewInternalServerError("SMREPO-INVARIANT-LOAD-ITERATE " + err.Error())
	}
	return stored, nil
}

func scanInvariants(rows *sql.Rows) (storedInvariants, error) {
	var item storedInvariants
	var payload []byte
	if err := rows.Scan(&item.submodelID, &payload); err != nil {
		return item, common.NewInternalServerError("SMREPO-INVARIANT-LOAD-SCAN " + err.Error())
	}
	var jsonables []any
	if err := json.Unmarshal(payload, &jsonables); err != nil {
		return item, common.NewInternalServerError("SMREPO-INVARIANT-LOAD-UNMARSHAL " + err.Error())
	}
	for _, jsonable := range jsonables {
		qualifier, err := jsonization.QualifierFromJsonable(jsonable)
		if err != nil {
			return item, common.NewInternalServerError(fmt.Sprintf("SMREPO-INVARIANT-LOAD-QUALIFIER Submodel '%s': %v", item.submodelID, err))
		}
		item.qualifiers = append(item.qualifiers, qualifier)
	}
	return item, nil
}

// violatedInvariants evaluates the invariants of one Submodel with one query.
// A stored invariant that is defective or unsupported is a server error: the
// client that writes the Submodel is not at fault (section 7.7).
func violatedInvariants(ctx context.Context, tx *sql.Tx, stored storedInvariants) ([]InvariantViolation, error) {
	invariants, err := ParseInvariants(stored.qualifiers)
	if IsUnsupportedOnly(err) {
		return nil, common.NewInternalServerError(fmt.Sprintf("%s Submodel '%s': %v", ErrUnsupportedContract, stored.submodelID, err))
	}
	if err != nil {
		return nil, common.NewInternalServerError(fmt.Sprintf("SMREPO-CONTRACT-INVALID Submodel '%s': %v", stored.submodelID, err))
	}
	target := Target{SubmodelID: stored.submodelID}
	found, err := evaluateContracts(ctx, tx, target, invariants, scope{}, noAccessRules)
	if err != nil {
		return nil, common.NewInternalServerError("SMREPO-INVARIANT-EVALUATE " + err.Error())
	}
	violations := make([]InvariantViolation, 0, len(found))
	for _, violation := range found {
		violations = append(violations, InvariantViolation{SubmodelID: stored.submodelID, Violation: violation})
	}
	return violations, nil
}

// discloseViolations marks the violations whose expressions the caller may read.
func discloseViolations(ctx context.Context, tx *sql.Tx, violations []InvariantViolation, disclose Disclosure) error {
	if disclose == nil {
		return nil
	}
	decided := map[string]bool{}
	for index := range violations {
		submodelID := violations[index].SubmodelID
		disclosed, known := decided[submodelID]
		if !known {
			var err error
			if disclosed, err = disclose(ctx, tx, submodelID); err != nil {
				return err
			}
			decided[submodelID] = disclosed
		}
		violations[index].Disclosed = disclosed
	}
	return nil
}
