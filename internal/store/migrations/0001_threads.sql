-- A thread is one conversation, and later one session pod and workspace.
-- Phase 1 only names and lists them; the columns for repos, model, status and
-- sessions arrive with the phases that use them.
CREATE TABLE threads (
    id          bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    title       text        NOT NULL CHECK (length(title) BETWEEN 1 AND 200),
    created_by  text        NOT NULL,
    created_at  timestamptz NOT NULL DEFAULT now(),
    updated_at  timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX threads_updated_at ON threads (updated_at DESC, id DESC);
