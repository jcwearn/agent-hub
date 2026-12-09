-- Auto mode lets Claude Code's classifier approve commands it judges safe
-- (the same check a local session runs), so only the rest reach the
-- permission cards. New threads start in it. Bypass is still never sent.
ALTER TABLE threads DROP CONSTRAINT threads_mode_check;
ALTER TABLE threads ADD CONSTRAINT threads_mode_check
    CHECK (mode IN ('default', 'acceptEdits', 'plan', 'auto'));
ALTER TABLE threads ALTER COLUMN mode SET DEFAULT 'auto';
