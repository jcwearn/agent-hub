-- The transcript. Every complete SDK message, and the hub's own records
-- (user messages, deliveries), is an event numbered per thread from
-- threads.last_seq, so SSE clients resume with Last-Event-ID. Token deltas are
-- streamed live and never stored.
CREATE TABLE turns (
    id             bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    thread_id      bigint      NOT NULL REFERENCES threads (id),
    session_id     bigint      NOT NULL REFERENCES sessions (id),
    -- agent: started with no user message, e.g. when a background task ends.
    started_by     text        NOT NULL CHECK (started_by IN ('user', 'agent')),
    status         text        NOT NULL DEFAULT 'running'
        CHECK (status IN ('running', 'completed', 'interrupted', 'failed')),
    -- The SDK result's usage block: tokens, not dollars.
    usage          jsonb,
    failure_reason text,
    started_at     timestamptz NOT NULL DEFAULT now(),
    ended_at       timestamptz,
    CHECK ((status = 'running') = (ended_at IS NULL))
);

CREATE UNIQUE INDEX turns_one_running_per_thread ON turns (thread_id) WHERE status = 'running';

CREATE TABLE events (
    thread_id  bigint      NOT NULL REFERENCES threads (id),
    seq        bigint      NOT NULL,
    turn_id    bigint REFERENCES turns (id),
    kind       text        NOT NULL CHECK (length(kind) BETWEEN 1 AND 64),
    payload    jsonb       NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (thread_id, seq)
);
