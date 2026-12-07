-- A session is one session pod's lifetime: created on a thread's first
-- message (or the first after a stop), ended by an idle stop, an eviction, a
-- manual stop or a crash. A thread has many sessions over time and at most one
-- live at once. The workspace PVC belongs to the thread, not the session, and
-- is named from the thread id, so it needs no column.
ALTER TABLE threads
    -- The model pinned from the UI's picker. NULL leaves agent-config's default.
    ADD COLUMN model    text CHECK (length(model) BETWEEN 1 AND 100),
    -- The last event sequence number handed out (see 0003_events.sql).
    ADD COLUMN last_seq bigint NOT NULL DEFAULT 0;

CREATE TABLE sessions (
    id             bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    thread_id      bigint      NOT NULL REFERENCES threads (id),
    pod            text        NOT NULL,
    -- starting: pod created, agent-host not yet connected. running: a turn or
    -- a background task is active. idle: connected and quiet, so it may be
    -- stopped or evicted. stopped and crashed are final.
    state          text        NOT NULL DEFAULT 'starting'
        CHECK (state IN ('starting', 'running', 'idle', 'stopping', 'stopped', 'crashed')),
    -- sha256 of the session's bearer token, never the token itself. Cleared
    -- when the session ends, which revokes the token.
    token_hash     bytea CHECK (octet_length(token_hash) = 32),
    started_at     timestamptz NOT NULL DEFAULT now(),
    last_active    timestamptz NOT NULL DEFAULT now(),
    stopped_at     timestamptz,
    stopped_reason text,
    CHECK ((state IN ('stopped', 'crashed')) = (token_hash IS NULL))
);

CREATE UNIQUE INDEX sessions_one_live_per_thread ON sessions (thread_id)
    WHERE state NOT IN ('stopped', 'crashed');
CREATE UNIQUE INDEX sessions_token_hash ON sessions (token_hash) WHERE token_hash IS NOT NULL;

-- What the user typed. A message stays queued until agent-host hands it to the
-- SDK; client_id makes a retried POST a no-op.
CREATE TABLE messages (
    id           bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    thread_id    bigint      NOT NULL REFERENCES threads (id),
    client_id    uuid        NOT NULL,
    text         text        NOT NULL CHECK (length(text) BETWEEN 1 AND 100000),
    state        text        NOT NULL DEFAULT 'queued' CHECK (state IN ('queued', 'delivered', 'failed')),
    created_by   text        NOT NULL,
    created_at   timestamptz NOT NULL DEFAULT now(),
    delivered_at timestamptz,
    UNIQUE (thread_id, client_id)
);

CREATE INDEX messages_queued ON messages (thread_id, id) WHERE state = 'queued';
