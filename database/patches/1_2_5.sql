-- ============================================================================
-- Project        : Eclipse BaSyx
-- Organization   : Fraunhofer IESE
-- File Type      : SQL Patch Script
-- Patch Version  : 1.2.5
-- Metamodel Ver. : 3.2
-- ----------------------------------------------------------------------------
-- Description:
--   Adds the snapshot of the values at invocation time that the postconditions
--   of an asynchronous Operation invocation read through $old. The database
--   deletes a snapshot as soon as its job leaves the state Running.
--
-- Copyright (c) Eclipse BaSyx Authors and Fraunhofer IESE
-- SPDX-License-Identifier: MIT
-- ============================================================================

CREATE TABLE IF NOT EXISTS operation_contract_snapshot (
  handle_id TEXT PRIMARY KEY REFERENCES async_job(handle_id) ON DELETE CASCADE,
  snapshot JSONB NOT NULL,
  created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE OR REPLACE FUNCTION cleanup_terminal_operation_contract_snapshot()
RETURNS TRIGGER AS $$
BEGIN
  IF OLD.execution_state = 'Running' AND NEW.execution_state <> 'Running' THEN
    DELETE FROM operation_contract_snapshot WHERE handle_id = NEW.handle_id;
  END IF;
  RETURN NEW;
END;
$$ LANGUAGE plpgsql;

DROP TRIGGER IF EXISTS trg_cleanup_terminal_operation_contract_snapshot ON async_job;
CREATE TRIGGER trg_cleanup_terminal_operation_contract_snapshot
AFTER UPDATE OF execution_state ON async_job
FOR EACH ROW
EXECUTE FUNCTION cleanup_terminal_operation_contract_snapshot();

UPDATE basyxsystem
SET schema_version = 'v1.2.5',
    state = 'clean'
WHERE identifier = (
  SELECT identifier
  FROM basyxsystem
  ORDER BY identifier ASC
  LIMIT 1
);
