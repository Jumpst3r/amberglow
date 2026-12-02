-- Removes what the abandoned offline-sync history (its migrations 080-085,
-- see repairDivergedHistory in db.go) left in databases it ran on: staging,
-- and any database migrated from that branch. Nothing in this history uses
-- any of it. On a database that never saw that branch, every statement here
-- is a no-op.
--
-- The triggers go first. That history put row triggers on live tables
-- (documents, collections, tags, highlights, notes, conversations,
-- user_preferences, ...) that insert into offline_sync_events on every
-- write. Dropping the table under them would make every one of those writes
-- fail. They are found by the functions they run rather than by table name,
-- so a table that no longer exists cannot make this migration fail.
DO $$
DECLARE
    t record;
BEGIN
    FOR t IN
        SELECT tg.tgname, c.relname
        FROM pg_trigger tg
        JOIN pg_class c ON c.oid = tg.tgrelid
        JOIN pg_namespace n ON n.oid = c.relnamespace
        JOIN pg_proc p ON p.oid = tg.tgfoid
        WHERE n.nspname = 'public'
          AND NOT tg.tgisinternal
          AND p.proname IN ('capture_offline_sync_event',
                            'capture_offline_note_update',
                            'capture_offline_sync_account_event')
    LOOP
        EXECUTE format('DROP TRIGGER IF EXISTS %I ON public.%I', t.tgname, t.relname);
    END LOOP;
END $$;

DROP FUNCTION IF EXISTS capture_offline_sync_event();
DROP FUNCTION IF EXISTS capture_offline_note_update();
DROP FUNCTION IF EXISTS capture_offline_sync_account_event();
DROP FUNCTION IF EXISTS offline_sync_ignored(TEXT);
DROP FUNCTION IF EXISTS offline_sync_unchanged(JSONB, JSONB, TEXT);

DROP TABLE IF EXISTS offline_sync_events;
DROP TABLE IF EXISTS offline_sync_batches;
DROP TABLE IF EXISTS offline_sync_pruned;
DROP TABLE IF EXISTS offline_sync_accounts;
DROP TABLE IF EXISTS document_note_updates;
DROP TABLE IF EXISTS idempotency_keys;
