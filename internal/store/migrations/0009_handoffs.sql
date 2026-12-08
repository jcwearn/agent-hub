-- Handoff cards: steps the agent cannot take itself (a kubectl against the
-- cluster, a login, a click in some UI), raised with request_user_action.
-- The tool returns at once; the user's answer reaches the agent as a message
-- (message_id), queued in the same transaction that records it.
CREATE TABLE handoffs (
    id          bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    thread_id   bigint      NOT NULL REFERENCES threads (id),
    -- The card's id, from agent-host.
    request_id  text        NOT NULL UNIQUE,
    title       text        NOT NULL,
    why         text        NOT NULL,
    branch      text        NOT NULL DEFAULT '',
    commands    jsonb       NOT NULL CHECK (jsonb_typeof(commands) = 'array'),
    expected    text        NOT NULL,
    status      text        NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'done', 'declined')),
    -- done, output (done, with what the commands printed) or declined.
    response    text        CHECK (response IN ('done', 'output', 'declined')),
    response_text text      NOT NULL DEFAULT '',
    message_id  bigint      REFERENCES messages (id),
    decided_by  text,
    decided_at  timestamptz,
    created_at  timestamptz NOT NULL DEFAULT now(),
    CHECK ((status = 'pending') = (response IS NULL)),
    CHECK ((status = 'declined') = (response IS NOT DISTINCT FROM 'declined'))
);

CREATE INDEX handoffs_thread ON handoffs (thread_id, id);
