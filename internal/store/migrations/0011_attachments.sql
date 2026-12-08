-- Files attached to messages. The composer uploads each as it is picked,
-- unattached; the message that sends it claims it. Images reach the model as
-- image blocks, other files land in the workspace.
CREATE TABLE attachments (
    id         bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    thread_id  bigint      NOT NULL REFERENCES threads (id),
    message_id bigint      REFERENCES messages (id),
    name       text        NOT NULL CHECK (length(name) BETWEEN 1 AND 200),
    media_type text        NOT NULL,
    size       integer     NOT NULL CHECK (size BETWEEN 1 AND 10485760),
    data       bytea       NOT NULL,
    created_by text        NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX attachments_message ON attachments (message_id) WHERE message_id IS NOT NULL;

-- A message may now be only attachments; the API still refuses a blank one
-- without any.
ALTER TABLE messages DROP CONSTRAINT messages_text_check;
ALTER TABLE messages ADD CONSTRAINT messages_text_check CHECK (length(text) <= 100000);
