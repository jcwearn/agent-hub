-- Secret cards: the agent asks the user to create Bitwarden secrets that an
-- ExternalSecret on its branch reads, through request_secret. The controller
-- checks the file first (internal/secrets) and records only metadata: no
-- column holds, or is meant to hold, a secret value. The only free text is
-- the agent's description of each key. The user's answer reaches the agent
-- as a message (message_id), queued in the same transaction that records it.
CREATE TABLE secret_requests (
    id             bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    thread_id      bigint      NOT NULL REFERENCES threads (id),
    -- The card's id, minted by the controller.
    request_id     text        NOT NULL UNIQUE,
    repo           text        NOT NULL,
    branch         text        NOT NULL,
    path           text        NOT NULL,
    namespace      text        NOT NULL,
    -- The ExternalSecrets' names in the file.
    names          jsonb       NOT NULL CHECK (jsonb_typeof(names) = 'array'),
    -- What the check read: the branch head, its merge base, the default
    -- branch's tip, and the file's sha256.
    commit_sha     text        NOT NULL,
    merge_base     text        NOT NULL,
    main_commit    text        NOT NULL,
    digest         text        NOT NULL,
    -- The commit the last re-check (on approve or created) passed at; the
    -- merge watch compares the merged file with it.
    checked_commit text        NOT NULL DEFAULT '',
    -- [{name, store, class, reasons, description, kind}] for each key the
    -- branch adds.
    keys           jsonb       NOT NULL CHECK (jsonb_typeof(keys) = 'array'),
    status         text        NOT NULL CHECK (status IN ('needs_approval', 'pending', 'created', 'declined', 'synced_notified')),
    -- Why the user declined, from a fixed list; never free text.
    reason         text        CHECK (reason IN ('wrong_keys', 'not_now', 'use_handoff', 'other')),
    pr_number      integer,
    message_id     bigint      REFERENCES messages (id),
    approved_by    text,
    approved_at    timestamptz,
    decided_by     text,
    decided_at     timestamptz,
    created_at     timestamptz NOT NULL DEFAULT now(),
    CHECK ((status = 'declined') = (reason IS NOT NULL)),
    CHECK ((status IN ('needs_approval', 'pending')) = (decided_by IS NULL))
);

CREATE INDEX secret_requests_thread ON secret_requests (thread_id, id);

-- One open card per file: a second request_secret for it waits until the
-- first is answered.
CREATE UNIQUE INDEX secret_requests_open ON secret_requests (repo, branch, path)
    WHERE status IN ('needs_approval', 'pending');
