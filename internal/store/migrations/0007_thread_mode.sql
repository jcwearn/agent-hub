-- The permission mode a thread's session runs in, from the UI's picker or
-- from the session itself (approving a plan leaves plan mode). A new session
-- pod starts in it. The hub offers only these three; agent-config cannot widen
-- them, because the SDK's auto and bypass modes are never sent.
ALTER TABLE threads
    ADD COLUMN mode text NOT NULL DEFAULT 'acceptEdits'
        CHECK (mode IN ('default', 'acceptEdits', 'plan'));
