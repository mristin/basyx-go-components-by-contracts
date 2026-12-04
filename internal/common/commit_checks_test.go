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
	"context"
	"database/sql"
	"errors"
	"net/http"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/eclipse-basyx/basyx-go-components/internal/common/conditional"
	"github.com/stretchr/testify/require"
)

type statusError struct{ status int }

func (e statusError) Error() string   { return "400 Bad Request: invariant violated" }
func (e statusError) HTTPStatus() int { return e.status }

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

func registerSubmodelCheck(t *testing.T, check conditional.CommitCheck) {
	t.Helper()
	previous, _ := conditional.CommitCheckFor(conditional.KindSubmodel)
	conditional.RegisterCommitCheck(conditional.KindSubmodel, check)
	t.Cleanup(func() { conditional.RegisterCommitCheck(conditional.KindSubmodel, previous) })
}

func touchSubmodels(t *testing.T, tx *sql.Tx, mock sqlmock.Sqlmock, ops map[string]conditional.Operation) {
	t.Helper()
	for identifier, op := range ops {
		require.NoError(t, conditional.Touch(context.Background(), tx, conditional.Ref(conditional.KindSubmodel, identifier), op))
	}
	mock.ExpectQuery(`INSERT INTO "resource_revision"`).
		WillReturnRows(sqlmock.NewRows([]string{"kind", "identifier", "revision"}).AddRow("submodel", "sm-a", 1))
}

func TestCommitTransactionChecksChangedSubmodelsBetweenFlushAndCommit(t *testing.T) {
	tx, mock := beginMockTx(t)
	var checked []string
	registerSubmodelCheck(t, func(ctx context.Context, checkTx *sql.Tx, identifiers []string) error {
		checked = identifiers
		var probe int
		return checkTx.QueryRowContext(ctx, "SELECT 1").Scan(&probe)
	})
	touchSubmodels(t, tx, mock, map[string]conditional.Operation{"sm-a": conditional.OpUpdate, "sm-b": conditional.OpDelete})
	mock.ExpectQuery(`SELECT 1`).WillReturnRows(sqlmock.NewRows([]string{"probe"}).AddRow(1))
	mock.ExpectCommit()

	require.NoError(t, CommitTransaction(tx))
	require.Equal(t, []string{"sm-a"}, checked)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestCommitTransactionRollsBackAndKeepsTheTypeOfAFailedCheck(t *testing.T) {
	tx, mock := beginMockTx(t)
	registerSubmodelCheck(t, func(context.Context, *sql.Tx, []string) error {
		return statusError{status: http.StatusBadRequest}
	})
	touchSubmodels(t, tx, mock, map[string]conditional.Operation{"sm-a": conditional.OpUpdate})
	mock.ExpectRollback()

	err := CommitError("SMREPO-TEST-COMMIT", CommitTransaction(tx))
	var kept statusError
	require.True(t, errors.As(err, &kept))
	require.True(t, IsErrBadRequest(err))
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestCommitTransactionRefusesAChangedSubmodelWithoutCheck(t *testing.T) {
	tx, mock := beginMockTx(t)
	registerSubmodelCheck(t, nil)
	touchSubmodels(t, tx, mock, map[string]conditional.Operation{"sm-a": conditional.OpUpdate})
	mock.ExpectRollback()

	err := CommitTransaction(tx)
	require.ErrorContains(t, err, "COMMON-COMMITTX-NOINVARIANTCHECK")
	require.NoError(t, mock.ExpectationsWereMet())
}
