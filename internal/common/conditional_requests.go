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

package common

import (
	"database/sql"
	"errors"

	"github.com/eclipse-basyx/basyx-go-components/internal/common/conditional"
	"github.com/eclipse-basyx/basyx-go-components/internal/common/model"
)

// kindsRequiringCommitCheck are the resource kinds whose changes must be
// checked before commit. A change of such a resource without a registered
// check is refused, so the check cannot be skipped silently.
var kindsRequiringCommitCheck = map[conditional.Kind]bool{conditional.KindSubmodel: true}

// CommitTransaction writes the pending resource revisions of tx, evaluates the
// request's preconditions and commits. Every write transaction must commit
// through it, so resource revisions change in the same transaction as the
// resources. On error nothing is committed and tx is rolled back.
func CommitTransaction(tx *sql.Tx) error {
	flushed, err := conditional.FlushTx(tx)
	if err == nil {
		err = runCommitChecks(tx, flushed)
	}
	if err != nil {
		_ = tx.Rollback()
		return err
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	flushed.Committed()
	return nil
}

// runCommitChecks runs the registered check of every kind of resource that the
// transaction changed, such as the invariants of Submodels, in tx.
func runCommitChecks(tx *sql.Tx, flushed *conditional.Flushed) error {
	for _, kind := range flushed.ChangedKinds() {
		check, registered := conditional.CommitCheckFor(kind)
		if !registered {
			if kindsRequiringCommitCheck[kind] {
				return NewInternalServerError("COMMON-COMMITTX-NOINVARIANTCHECK no commit check is registered for changed resources of kind " + string(kind))
			}
			continue
		}
		if err := check(flushed.Context(), tx, flushed.Changed(kind)); err != nil {
			return err
		}
	}
	return nil
}

// RollbackTransaction rolls tx back and drops its pending revision changes.
func RollbackTransaction(tx *sql.Tx) error {
	conditional.Discard(tx)
	return tx.Rollback()
}

// CommitError wraps a CommitTransaction error with an error code. Errors that
// determine their own status keep their type, so failed or missing
// preconditions are answered with 412 or 428 and violated invariants with 400.
func CommitError(code string, err error) error {
	var statusErr model.StatusError
	if conditional.IsPreconditionError(err) || errors.As(err, &statusErr) {
		return err
	}
	return NewInternalServerError(code + " " + err.Error())
}

// NewConditionalGuard creates the conditional request guard of a service.
func NewConditionalGuard(cfg *Config) *conditional.Guard {
	options := conditional.Options{DecodeIdentifier: DecodeString}
	if cfg != nil {
		options.RequireIfMatch = cfg.Server.ConditionalRequests.RequireIfMatch
	}
	return conditional.NewGuard(options)
}
