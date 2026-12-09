-- New threads start in acceptEdits again. Auto stays allowed for the picker;
-- plan mode uses the same classifier for its read-only checks.
ALTER TABLE threads ALTER COLUMN mode SET DEFAULT 'acceptEdits';
