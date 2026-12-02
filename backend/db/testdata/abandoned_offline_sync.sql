-- Test fixture, not a migration: the shape the abandoned offline-sync history
-- (its migrations 080-085) left in a database, trimmed to what
-- repairDivergedHistory and migration 000086 act on. Its row trigger on
-- documents writes to offline_sync_events, as the original did on every
-- write to the synced tables.
CREATE TABLE IF NOT EXISTS offline_sync_events (
    seq        BIGSERIAL PRIMARY KEY,
    owner_id   TEXT NOT NULL,
    table_name TEXT NOT NULL,
    row_id     TEXT NOT NULL,
    op         TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS offline_sync_batches (id BIGSERIAL PRIMARY KEY);
CREATE TABLE IF NOT EXISTS idempotency_keys (owner_id TEXT, key TEXT, PRIMARY KEY (owner_id, key));

CREATE OR REPLACE FUNCTION capture_offline_sync_event() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    INSERT INTO offline_sync_events (owner_id, table_name, row_id, op)
    VALUES (COALESCE(NEW.user_id, OLD.user_id), TG_TABLE_NAME, COALESCE(NEW.id, OLD.id)::text, TG_OP);
    RETURN NULL;
END $$;

DROP TRIGGER IF EXISTS offline_sync_documents ON documents;
CREATE TRIGGER offline_sync_documents AFTER INSERT OR UPDATE OR DELETE ON documents
    FOR EACH ROW EXECUTE FUNCTION capture_offline_sync_event();
