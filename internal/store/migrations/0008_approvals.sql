-- Things an agent needs a person to approve. Phase 4.3 adds the first kind,
-- github_action: a GitHub action the capability table puts in the "needs
-- approval" column (a push to a branch the thread did not create, labels,
-- closing someone else's PR or issue, workflow_dispatch).
--
-- agent-host recognises such a command before it runs and asks through a
-- permission card; the rows for that card are written when it is raised, from
-- what agent-host resolved, never from the browser. Approving the card turns
-- them into grants: each lets one matching request through the github-proxy
-- before it expires.
CREATE TABLE approvals (
    id          bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    thread_id   bigint      NOT NULL REFERENCES threads (id),
    kind        text        NOT NULL CHECK (kind IN ('github_action')),
    -- The permission request (card) that asked for it.
    request_id  text        NOT NULL,
    -- Its position among that card's approvals, so a resent request is
    -- stored once.
    idx         int         NOT NULL,
    status      text        NOT NULL DEFAULT 'pending'
        CHECK (status IN ('pending', 'approved', 'rejected', 'used')),
    -- What it covers: push (target refs/heads/...), label or close (target an
    -- issue or PR number) or workflow. An empty target covers any of that
    -- action in the repo, for commands that do not name one.
    action      text        NOT NULL CHECK (action IN ('push', 'label', 'close', 'workflow')),
    repo        text        NOT NULL CHECK (repo = lower(repo) AND repo LIKE '%/%'),
    target      text        NOT NULL DEFAULT '',
    summary     text        NOT NULL,
    decided_by  text,
    decided_at  timestamptz,
    expires_at  timestamptz,
    used_at     timestamptz,
    created_at  timestamptz NOT NULL DEFAULT now(),
    UNIQUE (request_id, idx),
    CHECK ((status = 'pending') = (decided_at IS NULL)),
    CHECK ((status IN ('approved', 'used')) = (expires_at IS NOT NULL))
);

CREATE INDEX approvals_grants ON approvals (thread_id, repo, action) WHERE status = 'approved';
