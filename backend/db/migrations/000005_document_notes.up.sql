CREATE TABLE document_notes (
    document_id UUID PRIMARY KEY REFERENCES documents(id) ON DELETE CASCADE,
    yjs_state   BYTEA NOT NULL DEFAULT '',
    markdown    TEXT NOT NULL DEFAULT '',
    updated_at  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_by  TEXT NOT NULL DEFAULT ''
);
