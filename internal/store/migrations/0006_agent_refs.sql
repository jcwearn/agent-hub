-- Branches agents created through the github-proxy, and the thread that
-- created each. A thread may push (and force-push) only the agent/ branches
-- it owns; any other branch needs approval. Repo names are stored lower-cased,
-- as GitHub compares them; ref names are case-sensitive, as git's are.
CREATE TABLE agent_refs (
    repo       text        NOT NULL CHECK (repo = lower(repo) AND repo LIKE '%/%'),
    ref        text        NOT NULL CHECK (ref LIKE 'refs/heads/agent/%'),
    thread_id  bigint      NOT NULL REFERENCES threads (id),
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (repo, ref)
);
