-- A merge card is a handoff card that waits for a pull request to merge
-- (await_merge). Its repo and branch are what agent-hub checks on GitHub
-- before it tells the agent the pull request is merged.
ALTER TABLE handoffs ADD COLUMN kind text NOT NULL DEFAULT 'action' CHECK (kind IN ('action', 'merge'));
ALTER TABLE handoffs ADD COLUMN repo text NOT NULL DEFAULT '';
ALTER TABLE handoffs ADD CHECK (kind = 'action' OR (repo <> '' AND branch <> ''));
