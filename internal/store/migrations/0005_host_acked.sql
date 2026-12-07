-- The highest frame seq agent-host has sent that the controller has applied.
-- A pod outlives controller restarts, so this survives them: on a reconnect
-- the controller's welcome tells the host where to resume, and a resent frame
-- at or below it is skipped instead of being recorded twice.
ALTER TABLE sessions ADD COLUMN host_acked bigint NOT NULL DEFAULT 0;
