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
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/doug-martin/goqu/v9"
	_ "github.com/doug-martin/goqu/v9/dialect/postgres" // registers the postgres dialect
)

const contractSnapshotTable = "operation_contract_snapshot"

// ErrSnapshotRejected reports that a snapshot was not stored because its job is no longer running.
var ErrSnapshotRejected = errors.New("asynchronous job is no longer running; snapshot not stored")

type snapshotStore interface {
	PutSnapshot(ctx context.Context, handleID string, managerKey string, snapshot []byte) (bool, error)
	GetSnapshot(ctx context.Context, handleID string, managerKey string) ([]byte, bool, error)
}

// PutSnapshot stores the snapshot of a running job. The store deletes it as
// soon as the job leaves the state Running. It returns ErrSnapshotRejected if
// the job is no longer running.
func (m *Manager) PutSnapshot(ctx context.Context, handleID string, snapshot []byte) error {
	store, ok := m.store.(snapshotStore)
	if !ok {
		return errors.New("ASYNCJOB-PUTSNAPSHOT-UNSUPPORTED snapshot storage is unavailable")
	}
	stored, err := store.PutSnapshot(ctx, handleID, m.prefix, snapshot)
	if err != nil {
		return fmt.Errorf("ASYNCJOB-PUTSNAPSHOT-EXECUTE %w", err)
	}
	if !stored {
		return fmt.Errorf("ASYNCJOB-PUTSNAPSHOT-REJECTED %w", ErrSnapshotRejected)
	}
	return nil
}

// Snapshot returns the snapshot of a running job, if one is stored.
func (m *Manager) Snapshot(ctx context.Context, handleID string) ([]byte, bool, error) {
	store, ok := m.store.(snapshotStore)
	if !ok {
		return nil, false, errors.New("ASYNCJOB-GETSNAPSHOT-UNSUPPORTED snapshot storage is unavailable")
	}
	snapshot, found, err := store.GetSnapshot(ctx, handleID, m.prefix)
	if err != nil {
		return nil, false, fmt.Errorf("ASYNCJOB-GETSNAPSHOT-EXECUTE %w", err)
	}
	return snapshot, found, nil
}

// PutSnapshot inserts the snapshot only while the job is running, so no row
// can outlive the job's transition out of Running.
func (s *postgresStore) PutSnapshot(ctx context.Context, handleID string, managerKey string, snapshot []byte) (bool, error) {
	runningJob := goqu.From(asyncJobTable).
		Select(goqu.C("handle_id"), goqu.Cast(goqu.V(string(snapshot)), "JSONB")).
		Where(goqu.Ex{
			"handle_id":       handleID,
			"manager_key":     managerKey,
			"execution_state": executionStateRunning,
		})
	query, args, err := s.dialect.Insert(contractSnapshotTable).
		Cols("handle_id", "snapshot").
		FromQuery(runningJob).
		Prepared(true).
		ToSQL()
	if err != nil {
		return false, fmt.Errorf("ASYNCJOB-PGPUTSNAPSHOT-BUILDQUERY %w", err)
	}
	result, err := s.db.ExecContext(ctx, query, args...)
	if err != nil {
		return false, fmt.Errorf("ASYNCJOB-PGPUTSNAPSHOT-EXECQUERY %w", err)
	}
	return affected(result)
}

// GetSnapshot reads the snapshot of a job of managerKey.
func (s *postgresStore) GetSnapshot(ctx context.Context, handleID string, managerKey string) ([]byte, bool, error) {
	query, args, err := s.dialect.From(goqu.T(contractSnapshotTable).As("snapshot_row")).
		Join(goqu.T(asyncJobTable).As("job"), goqu.On(goqu.I("job.handle_id").Eq(goqu.I("snapshot_row.handle_id")))).
		Select(goqu.I("snapshot_row.snapshot")).
		Where(goqu.I("snapshot_row.handle_id").Eq(handleID), goqu.I("job.manager_key").Eq(managerKey)).
		Prepared(true).
		ToSQL()
	if err != nil {
		return nil, false, fmt.Errorf("ASYNCJOB-PGGETSNAPSHOT-BUILDQUERY %w", err)
	}
	var snapshot []byte
	err = s.db.QueryRowContext(ctx, query, args...).Scan(&snapshot)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("ASYNCJOB-PGGETSNAPSHOT-EXECQUERY %w", err)
	}
	return snapshot, true, nil
}

// PutSnapshot keeps the snapshot with the running job record.
func (s *memoryStore) PutSnapshot(_ context.Context, handleID string, managerKey string, snapshot []byte) (bool, error) {
	s.Lock()
	defer s.Unlock()
	record, found := s.records[handleID]
	if !found || record.ManagerKey != managerKey || record.ExecutionState != executionStateRunning {
		return false, nil
	}
	s.snapshots[handleID] = append([]byte(nil), snapshot...)
	return true, nil
}

// GetSnapshot returns the snapshot kept with the job record.
func (s *memoryStore) GetSnapshot(_ context.Context, handleID string, managerKey string) ([]byte, bool, error) {
	s.Lock()
	defer s.Unlock()
	record, found := s.records[handleID]
	snapshot, hasSnapshot := s.snapshots[handleID]
	if !found || !hasSnapshot || record.ManagerKey != managerKey {
		return nil, false, nil
	}
	return append([]byte(nil), snapshot...), true, nil
}
