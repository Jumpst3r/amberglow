-- Library change events. When a paper enters, leaves or changes in someone's
-- library, tell that person's open sessions over the live event stream
-- (jobevents, channel job_events) instead of having every tab poll for it.
--
-- Two topics, matching the two lists a client holds:
--   * "library": the reader's own list (GET /user/documents). Sent to the
--     paper's owner and to the owner of every collection it is filed or
--     linked in: the same set of papers GetLibraryVersion fingerprints.
--   * "shared-library": a shared collection's list (GET /user/shared/documents).
--     Sent to each member of the collection or of any collection above it,
--     with the collection their membership is on, which is the list the
--     client re-reads.
--
-- Triggers, not calls from Go: documents are written from the API, the worker,
-- imports and maintenance passes, and a trigger cannot be forgotten by a new
-- write path. They are statement-level with transition tables, so a bulk
-- update costs one recipient query, not one per row. pg_notify drops a
-- payload identical to one already sent in the same transaction, so a burst
-- reaches each recipient once.
--
-- An update counts when it moves what the library fingerprint reads
-- (updated_at, deleted_at) or where the paper is filed (user_id,
-- collection_id). Bookkeeping writes such as dblp_checked_at do not set
-- updated_at and stay silent, as the fingerprint poll did.
--
-- The payloads decode as jobevents.Event. Notifying is best-effort: a failure
-- must never fail the write that caused it, so errors are swallowed.

CREATE OR REPLACE FUNCTION library_change_notify(owner_ids TEXT[], collection_ids UUID[])
RETURNS void AS $$
BEGIN
    PERFORM pg_notify('job_events', json_build_object('user_id', u, 'topic', 'library')::text)
    FROM (
        SELECT unnest(owner_ids) AS u
        UNION
        SELECT owner_id FROM collections WHERE id = ANY(collection_ids)
    ) r
    WHERE u IS NOT NULL AND u <> '';

    PERFORM pg_notify('job_events', json_build_object('user_id', cm.user_id, 'topic', 'shared-library', 'collection_id', cm.collection_id)::text)
    FROM (
        WITH RECURSIVE above AS (
            SELECT id, parent_id FROM collections WHERE id = ANY(collection_ids)
            UNION
            SELECT c.id, c.parent_id FROM collections c JOIN above a ON c.id = a.parent_id
        )
        SELECT DISTINCT m.user_id, m.collection_id
        FROM collection_members m
        WHERE m.collection_id IN (SELECT id FROM above)
    ) cm;
EXCEPTION WHEN OTHERS THEN
    RAISE WARNING 'library_change_notify: %', SQLERRM;
END;
$$ LANGUAGE plpgsql;

CREATE OR REPLACE FUNCTION documents_library_notify() RETURNS trigger AS $$
DECLARE
    owners TEXT[];
    cols   UUID[];
BEGIN
    IF TG_OP = 'INSERT' THEN
        SELECT array_agg(DISTINCT user_id), array_agg(DISTINCT collection_id) FILTER (WHERE collection_id IS NOT NULL)
        INTO owners, cols FROM new_rows;
    ELSIF TG_OP = 'DELETE' THEN
        SELECT array_agg(DISTINCT user_id), array_agg(DISTINCT collection_id) FILTER (WHERE collection_id IS NOT NULL)
        INTO owners, cols FROM old_rows;
    ELSE
        WITH changed AS (
            SELECT n.id, n.user_id AS new_user, o.user_id AS old_user,
                   n.collection_id AS new_col, o.collection_id AS old_col
            FROM new_rows n JOIN old_rows o ON o.id = n.id
            WHERE n.updated_at IS DISTINCT FROM o.updated_at
               OR n.deleted_at IS DISTINCT FROM o.deleted_at
               OR n.user_id IS DISTINCT FROM o.user_id
               OR n.collection_id IS DISTINCT FROM o.collection_id
        )
        SELECT
            (SELECT array_agg(DISTINCT u) FROM (SELECT new_user AS u FROM changed UNION SELECT old_user FROM changed) x),
            (SELECT array_agg(DISTINCT c) FROM (
                SELECT new_col AS c FROM changed
                UNION SELECT old_col FROM changed
                UNION SELECT dc.collection_id FROM document_collections dc WHERE dc.document_id IN (SELECT id FROM changed)
            ) y WHERE c IS NOT NULL)
        INTO owners, cols;
    END IF;
    IF owners IS NOT NULL OR cols IS NOT NULL THEN
        PERFORM library_change_notify(COALESCE(owners, '{}'), COALESCE(cols, '{}'));
    END IF;
    RETURN NULL;
EXCEPTION WHEN OTHERS THEN
    RAISE WARNING 'documents_library_notify: %', SQLERRM;
    RETURN NULL;
END;
$$ LANGUAGE plpgsql;

-- A paper linked into (or out of) a collection enters (or leaves) its owner's
-- library and its members' shared list.
CREATE OR REPLACE FUNCTION document_collections_library_notify() RETURNS trigger AS $$
DECLARE
    cols UUID[];
BEGIN
    IF TG_OP = 'INSERT' THEN
        SELECT array_agg(DISTINCT collection_id) INTO cols FROM new_rows;
    ELSE
        SELECT array_agg(DISTINCT collection_id) INTO cols FROM old_rows;
    END IF;
    IF cols IS NOT NULL THEN
        PERFORM library_change_notify('{}', cols);
    END IF;
    RETURN NULL;
EXCEPTION WHEN OTHERS THEN
    RAISE WARNING 'document_collections_library_notify: %', SQLERRM;
    RETURN NULL;
END;
$$ LANGUAGE plpgsql;

-- A trigger with transition tables takes one event, hence one per operation.
DROP TRIGGER IF EXISTS documents_library_notify_ins ON documents;
DROP TRIGGER IF EXISTS documents_library_notify_upd ON documents;
DROP TRIGGER IF EXISTS documents_library_notify_del ON documents;
CREATE TRIGGER documents_library_notify_ins AFTER INSERT ON documents
    REFERENCING NEW TABLE AS new_rows
    FOR EACH STATEMENT EXECUTE FUNCTION documents_library_notify();
CREATE TRIGGER documents_library_notify_upd AFTER UPDATE ON documents
    REFERENCING OLD TABLE AS old_rows NEW TABLE AS new_rows
    FOR EACH STATEMENT EXECUTE FUNCTION documents_library_notify();
CREATE TRIGGER documents_library_notify_del AFTER DELETE ON documents
    REFERENCING OLD TABLE AS old_rows
    FOR EACH STATEMENT EXECUTE FUNCTION documents_library_notify();

DROP TRIGGER IF EXISTS document_collections_library_notify_ins ON document_collections;
DROP TRIGGER IF EXISTS document_collections_library_notify_del ON document_collections;
CREATE TRIGGER document_collections_library_notify_ins AFTER INSERT ON document_collections
    REFERENCING NEW TABLE AS new_rows
    FOR EACH STATEMENT EXECUTE FUNCTION document_collections_library_notify();
CREATE TRIGGER document_collections_library_notify_del AFTER DELETE ON document_collections
    REFERENCING OLD TABLE AS old_rows
    FOR EACH STATEMENT EXECUTE FUNCTION document_collections_library_notify();
