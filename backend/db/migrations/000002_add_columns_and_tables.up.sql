-- Add research paper detection and summary columns to documents.
ALTER TABLE documents ADD COLUMN IF NOT EXISTS is_research_paper BOOLEAN DEFAULT FALSE;
ALTER TABLE documents ADD COLUMN IF NOT EXISTS summary TEXT DEFAULT '';
ALTER TABLE documents ADD COLUMN IF NOT EXISTS sample_questions TEXT DEFAULT '';
ALTER TABLE documents ADD COLUMN IF NOT EXISTS collection TEXT DEFAULT '';

-- Document citations table.
CREATE TABLE IF NOT EXISTS document_citations (
    id             SERIAL PRIMARY KEY,
    document_id    UUID NOT NULL REFERENCES documents(id) ON DELETE CASCADE,
    raw_reference  TEXT NOT NULL,
    parsed_title   TEXT DEFAULT '',
    parsed_authors TEXT DEFAULT '',
    parsed_year    TEXT DEFAULT '',
    matched_doc_id UUID,
    created_at     TIMESTAMP DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_citations_doc ON document_citations(document_id);

-- DBLP columns on citations and documents.
ALTER TABLE document_citations ADD COLUMN IF NOT EXISTS dblp_rec TEXT DEFAULT '';
ALTER TABLE documents ADD COLUMN IF NOT EXISTS dblp_rec TEXT DEFAULT '';
ALTER TABLE documents ADD COLUMN IF NOT EXISTS content_hash TEXT DEFAULT '';
ALTER TABLE document_citations ADD COLUMN IF NOT EXISTS dblp_checked_at TIMESTAMP DEFAULT NULL;
ALTER TABLE documents ADD COLUMN IF NOT EXISTS dblp_checked_at TIMESTAMP DEFAULT NULL;

-- Follow-up conversations.
ALTER TABLE conversations ADD COLUMN IF NOT EXISTS parent_conversation_id UUID DEFAULT NULL;

-- Bibtex metadata columns for enriched library view.
ALTER TABLE documents ADD COLUMN IF NOT EXISTS venue TEXT DEFAULT '';
ALTER TABLE documents ADD COLUMN IF NOT EXISTS venue_type TEXT DEFAULT '';
ALTER TABLE documents ADD COLUMN IF NOT EXISTS pub_year TEXT DEFAULT '';
ALTER TABLE documents ADD COLUMN IF NOT EXISTS pages TEXT DEFAULT '';
ALTER TABLE documents ADD COLUMN IF NOT EXISTS volume TEXT DEFAULT '';
ALTER TABLE documents ADD COLUMN IF NOT EXISTS number TEXT DEFAULT '';
ALTER TABLE documents ADD COLUMN IF NOT EXISTS publisher TEXT DEFAULT '';
ALTER TABLE documents ADD COLUMN IF NOT EXISTS doi TEXT DEFAULT '';
ALTER TABLE documents ADD COLUMN IF NOT EXISTS bibtex_url TEXT DEFAULT '';
ALTER TABLE documents ADD COLUMN IF NOT EXISTS raw_bibtex TEXT DEFAULT '';

-- Citation counts from OpenCitations.
ALTER TABLE documents ADD COLUMN IF NOT EXISTS citation_count INTEGER DEFAULT NULL;
ALTER TABLE documents ADD COLUMN IF NOT EXISTS citation_count_fetched_at TIMESTAMP DEFAULT NULL;

-- Citing papers table.
CREATE TABLE IF NOT EXISTS citing_papers (
    id          SERIAL PRIMARY KEY,
    document_id UUID NOT NULL REFERENCES documents(id) ON DELETE CASCADE,
    citing_doi  TEXT NOT NULL,
    title       TEXT DEFAULT '',
    authors     TEXT DEFAULT '',
    pub_year    TEXT DEFAULT '',
    venue       TEXT DEFAULT '',
    fetched_at  TIMESTAMP DEFAULT NOW(),
    UNIQUE(document_id, citing_doi)
);

CREATE INDEX IF NOT EXISTS idx_citing_papers_doc ON citing_papers(document_id);

-- DOI for references resolved via OpenCitations.
ALTER TABLE document_citations ADD COLUMN IF NOT EXISTS reference_doi TEXT DEFAULT '';

-- Indexes for filtering by year and venue.
CREATE INDEX IF NOT EXISTS idx_documents_user_year ON documents(user_id, pub_year);
CREATE INDEX IF NOT EXISTS idx_documents_user_venue ON documents(user_id, venue);

-- Views: user-defined groupings of documents by tags.
CREATE TABLE IF NOT EXISTS views (
    id         UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id    TEXT NOT NULL,
    collection TEXT DEFAULT '',
    name       TEXT NOT NULL,
    created_at TIMESTAMP DEFAULT NOW(),
    updated_at TIMESTAMP DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_views_user ON views(user_id);

CREATE TABLE IF NOT EXISTS view_tags (
    id         UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    view_id    UUID NOT NULL REFERENCES views(id) ON DELETE CASCADE,
    name       TEXT NOT NULL,
    position   INTEGER DEFAULT 0,
    created_at TIMESTAMP DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_view_tags_view ON view_tags(view_id);

CREATE TABLE IF NOT EXISTS view_document_tags (
    id          UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    view_tag_id UUID NOT NULL REFERENCES view_tags(id) ON DELETE CASCADE,
    document_id UUID NOT NULL REFERENCES documents(id) ON DELETE CASCADE,
    created_at  TIMESTAMP DEFAULT NOW(),
    UNIQUE(view_tag_id, document_id)
);

CREATE INDEX IF NOT EXISTS idx_view_doc_tags_tag ON view_document_tags(view_tag_id);

-- AI-generated view assignment metadata.
ALTER TABLE view_document_tags ADD COLUMN IF NOT EXISTS reasoning TEXT DEFAULT '';
ALTER TABLE view_document_tags ADD COLUMN IF NOT EXISTS confidence TEXT DEFAULT '';

-- Abstract extracted from PDF text.
ALTER TABLE documents ADD COLUMN IF NOT EXISTS abstract TEXT DEFAULT '';

-- Flat user tags (many-to-many with documents).
CREATE TABLE IF NOT EXISTS tags (
    id         UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id    TEXT NOT NULL,
    name       TEXT NOT NULL,
    color      TEXT DEFAULT '',
    created_at TIMESTAMP DEFAULT NOW(),
    UNIQUE(user_id, name)
);

CREATE INDEX IF NOT EXISTS idx_tags_user ON tags(user_id);

CREATE TABLE IF NOT EXISTS document_tags (
    document_id UUID NOT NULL REFERENCES documents(id) ON DELETE CASCADE,
    tag_id      UUID NOT NULL REFERENCES tags(id) ON DELETE CASCADE,
    created_at  TIMESTAMP DEFAULT NOW(),
    PRIMARY KEY (document_id, tag_id)
);

CREATE INDEX IF NOT EXISTS idx_doc_tags_doc ON document_tags(document_id);
CREATE INDEX IF NOT EXISTS idx_doc_tags_tag ON document_tags(tag_id);

-- User-created PDF text highlights with color coding and optional notes.
CREATE TABLE IF NOT EXISTS highlights (
    id              UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id         TEXT NOT NULL,
    document_id     UUID NOT NULL REFERENCES documents(id) ON DELETE CASCADE,
    selected_text   TEXT NOT NULL,
    color           TEXT NOT NULL DEFAULT 'amber',
    note            TEXT NOT NULL DEFAULT '',
    page_number     INTEGER NOT NULL DEFAULT 0,
    context_before  TEXT NOT NULL DEFAULT '',
    context_after   TEXT NOT NULL DEFAULT '',
    created_at      TIMESTAMPTZ DEFAULT NOW(),
    updated_at      TIMESTAMPTZ DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_highlights_doc_user ON highlights(document_id, user_id, page_number);

-- User preferences.
CREATE TABLE IF NOT EXISTS user_preferences (
    user_id                TEXT PRIMARY KEY,
    welcome_tour_dismissed BOOLEAN NOT NULL DEFAULT FALSE
);

ALTER TABLE user_preferences ADD COLUMN IF NOT EXISTS achievements JSONB NOT NULL DEFAULT '{}'::jsonb;

-- User registry: tracks sign-up approval status.
CREATE TABLE IF NOT EXISTS users (
    user_id     TEXT PRIMARY KEY,
    username    TEXT NOT NULL DEFAULT '',
    status      TEXT NOT NULL DEFAULT 'pending',
    created_at  TIMESTAMP DEFAULT NOW(),
    approved_at TIMESTAMP DEFAULT NULL
);

-- Auto-approve existing users so they are not disrupted.
INSERT INTO users (user_id, username, status, approved_at)
SELECT DISTINCT user_id, '', 'approved', NOW()
FROM documents
WHERE user_id <> ''
ON CONFLICT (user_id) DO NOTHING;

INSERT INTO users (user_id, username, status, approved_at)
SELECT DISTINCT user_id, '', 'approved', NOW()
FROM user_preferences
WHERE user_id <> ''
ON CONFLICT (user_id) DO NOTHING;
