-- The repos a thread works in: named with @repo in a message, or checked out
-- by the agent (checkout_repo). Each is cloned into the thread's workspace,
-- and sent to agent-host again whenever it connects.
CREATE TABLE thread_repos (
    thread_id bigint      NOT NULL REFERENCES threads (id),
    -- owner/name, lower-cased; the registry's spelling is in full_name.
    repo      text        NOT NULL CHECK (repo = lower(repo) AND repo LIKE '%/%'),
    full_name text        NOT NULL,
    added_by  text        NOT NULL,
    added_at  timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (thread_id, repo)
);
