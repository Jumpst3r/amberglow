-- Baseline schema: core tables as originally created.

CREATE TABLE IF NOT EXISTS documents (
    id                     UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    file_name              TEXT NOT NULL,
    description            TEXT DEFAULT '',
    authors                TEXT DEFAULT '',
    version                TEXT DEFAULT '',
    user_name              TEXT DEFAULT '',
    user_id                TEXT DEFAULT '',
    chunk_count            INTEGER DEFAULT 0,
    page_count             INTEGER DEFAULT 0,
    processing_duration_ms INTEGER DEFAULT 0,
    pdf_data               BYTEA,
    created_at             TIMESTAMP DEFAULT NOW(),
    updated_at             TIMESTAMP DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS conversations (
    id                UUID PRIMARY KEY,
    user_email        TEXT NOT NULL,
    query             TEXT NOT NULL,
    rewritten_query   TEXT DEFAULT '',
    answer            TEXT DEFAULT '',
    structured_answer TEXT DEFAULT '',
    sources           JSONB DEFAULT '[]',
    error             TEXT DEFAULT '',
    message           TEXT DEFAULT '',
    trace_id          TEXT DEFAULT '',
    duration_ms       INTEGER DEFAULT 0,
    created_at        TIMESTAMP DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_conversations_user ON conversations(user_email, created_at DESC);
