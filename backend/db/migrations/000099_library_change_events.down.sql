DROP TRIGGER IF EXISTS documents_library_notify_ins ON documents;
DROP TRIGGER IF EXISTS documents_library_notify_upd ON documents;
DROP TRIGGER IF EXISTS documents_library_notify_del ON documents;
DROP TRIGGER IF EXISTS document_collections_library_notify_ins ON document_collections;
DROP TRIGGER IF EXISTS document_collections_library_notify_del ON document_collections;
DROP FUNCTION IF EXISTS documents_library_notify();
DROP FUNCTION IF EXISTS document_collections_library_notify();
DROP FUNCTION IF EXISTS library_change_notify(TEXT[], UUID[]);
