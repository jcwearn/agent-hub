-- A thread whose turn stopped on a usage limit is resumed at resume_at.
-- resume_attempt counts the limits in a row; a completed turn resets it.
ALTER TABLE threads ADD COLUMN resume_at timestamptz;
ALTER TABLE threads ADD COLUMN resume_attempt int NOT NULL DEFAULT 0;
CREATE INDEX threads_resume_at ON threads (resume_at) WHERE resume_at IS NOT NULL;
