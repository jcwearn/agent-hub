-- Deleting a thread hides it and stops it from acting; the hourly GC
-- removes it for good once THREAD_PURGE_AFTER has passed. Until then it can
-- be restored.
ALTER TABLE threads ADD COLUMN deleted_at timestamptz;

CREATE INDEX threads_deleted_at ON threads (deleted_at) WHERE deleted_at IS NOT NULL;

-- Purging deletes a thread's turns; each delete checks events.turn_id.
CREATE INDEX events_turn_id ON events (turn_id) WHERE turn_id IS NOT NULL;
