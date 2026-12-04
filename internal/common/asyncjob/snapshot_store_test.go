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

package asyncjob

import (
	"errors"
	"regexp"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/stretchr/testify/require"
)

func TestMemorySnapshotLivesOnlyWhileJobRuns(t *testing.T) {
	manager := NewManager("ASYNC-TEST", time.Minute)
	handleID, err := manager.Start(t.Context(), "owner-a", StartOptions{JobKind: "test"})
	require.NoError(t, err)

	require.NoError(t, manager.PutSnapshot(t.Context(), handleID, []byte(`{"elements":{}}`)))
	snapshot, found, err := manager.Snapshot(t.Context(), handleID)
	require.NoError(t, err)
	require.True(t, found)
	require.JSONEq(t, `{"elements":{}}`, string(snapshot))

	require.NoError(t, manager.CompletePayload(t.Context(), handleID, map[string]any{}))
	_, found, err = manager.Snapshot(t.Context(), handleID)
	require.NoError(t, err)
	require.False(t, found)

	err = manager.PutSnapshot(t.Context(), handleID, []byte(`{}`))
	require.True(t, errors.Is(err, ErrSnapshotRejected))
}

func TestMemorySnapshotIsDeletedOnRecovery(t *testing.T) {
	manager := NewManager("ASYNC-TEST", time.Minute)
	manager.leaseDuration = time.Millisecond
	handleID, err := manager.Start(t.Context(), "owner-a", StartOptions{JobKind: "test"})
	require.NoError(t, err)
	require.NoError(t, manager.PutSnapshot(t.Context(), handleID, []byte(`{}`)))
	time.Sleep(2 * time.Millisecond)

	record, _, err := manager.Get(t.Context(), handleID)
	require.NoError(t, err)
	require.Equal(t, "Failed", record.ExecutionState)
	_, found, err := manager.Snapshot(t.Context(), handleID)
	require.NoError(t, err)
	require.False(t, found)
}

func TestPostgresPutSnapshotInsertsOnlyForRunningJob(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer func() { _ = db.Close() }()
	store := newPostgresStore(db)

	mock.ExpectExec(regexp.QuoteMeta(`INSERT INTO "operation_contract_snapshot" ("handle_id", "snapshot") SELECT "handle_id", CAST($1 AS JSONB) FROM "async_job" WHERE (("execution_state" = $2) AND ("handle_id" = $3) AND ("manager_key" = $4))`)).
		WithArgs(`{"aas":null}`, "Running", "handle-1", "SMREPO-ASYNC").
		WillReturnResult(sqlmock.NewResult(0, 0))

	stored, err := store.PutSnapshot(t.Context(), "handle-1", "SMREPO-ASYNC", []byte(`{"aas":null}`))
	require.NoError(t, err)
	require.False(t, stored)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestPostgresGetSnapshotReadsJobOfManager(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer func() { _ = db.Close() }()
	store := newPostgresStore(db)

	mock.ExpectQuery(regexp.QuoteMeta(`SELECT "snapshot_row"."snapshot" FROM "operation_contract_snapshot" AS "snapshot_row" INNER JOIN "async_job" AS "job" ON ("job"."handle_id" = "snapshot_row"."handle_id") WHERE (("snapshot_row"."handle_id" = $1) AND ("job"."manager_key" = $2))`)).
		WithArgs("handle-1", "SMREPO-ASYNC").
		WillReturnRows(sqlmock.NewRows([]string{"snapshot"}).AddRow([]byte(`{"elements":{}}`)))

	snapshot, found, err := store.GetSnapshot(t.Context(), "handle-1", "SMREPO-ASYNC")
	require.NoError(t, err)
	require.True(t, found)
	require.JSONEq(t, `{"elements":{}}`, string(snapshot))
	require.NoError(t, mock.ExpectationsWereMet())
}
