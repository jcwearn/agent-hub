-- Who did what, for review. Append-only: the trigger refuses every UPDATE,
-- DELETE and TRUNCATE, so a bug or a compromised controller cannot rewrite
-- history through the application's own connection. No foreign key to
-- threads, so a record never depends on what it describes.
CREATE TABLE audit_events (
    id        bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    at        timestamptz NOT NULL DEFAULT now(),
    actor     text        NOT NULL CHECK (length(actor) > 0),
    thread_id bigint,
    kind      text        NOT NULL CHECK (length(kind) > 0),
    target    text        NOT NULL DEFAULT '',
    decision  text        NOT NULL DEFAULT '',
    payload   jsonb       NOT NULL DEFAULT '{}'
);

CREATE INDEX audit_events_thread ON audit_events (thread_id, id) WHERE thread_id IS NOT NULL;

CREATE FUNCTION audit_events_append_only() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'audit_events is append-only';
END
$$;

CREATE TRIGGER audit_events_no_change BEFORE UPDATE OR DELETE ON audit_events
    FOR EACH ROW EXECUTE FUNCTION audit_events_append_only();
CREATE TRIGGER audit_events_no_truncate BEFORE TRUNCATE ON audit_events
    FOR EACH STATEMENT EXECUTE FUNCTION audit_events_append_only();
