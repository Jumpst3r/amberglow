-- OAuth 2.1 for MCP clients: an agent (Claude Code, Cursor, ...) registers
-- itself, the person approves it once in the browser, and the agent keeps
-- its access fresh with refresh tokens instead of a pasted token that runs
-- out after seven days.

-- Clients registered through dynamic client registration (RFC 7591). Public
-- clients only: no secret is issued or stored.
CREATE TABLE IF NOT EXISTS mcp_oauth_clients (
    client_id     TEXT PRIMARY KEY,
    client_name   TEXT NOT NULL DEFAULT '',
    redirect_uris TEXT[] NOT NULL,
    created_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    -- Set when someone first approves the client. A client nobody ever
    -- approved is pruned after a while; one that was approved keeps its
    -- registration, since the agent stores its client_id and reuses it.
    approved_at   TIMESTAMPTZ
);

-- One authorization request, from the agent's redirect to the consent page
-- until its code is exchanged. code_hash is set when the person approves,
-- with the account's session generation then (token_version): a code
-- approved before the person signed out everywhere is refused.
CREATE TABLE IF NOT EXISTS mcp_oauth_requests (
    id             TEXT PRIMARY KEY,
    client_id      TEXT NOT NULL REFERENCES mcp_oauth_clients (client_id) ON DELETE CASCADE,
    redirect_uri   TEXT NOT NULL,
    code_challenge TEXT NOT NULL,
    state          TEXT NOT NULL DEFAULT '',
    scope          TEXT NOT NULL DEFAULT '',
    user_id        TEXT REFERENCES users (user_id) ON DELETE CASCADE,
    token_version  INTEGER,
    code_hash      TEXT UNIQUE,
    created_at     TIMESTAMPTZ NOT NULL DEFAULT now(),
    expires_at     TIMESTAMPTZ NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_mcp_oauth_requests_expires_at ON mcp_oauth_requests (expires_at);

-- A connected app: what the person approved, listed in settings where it can
-- be revoked. token_version pins it to the account's session generation, so
-- "sign out everywhere" ends it too.
CREATE TABLE IF NOT EXISTS mcp_oauth_grants (
    id            TEXT PRIMARY KEY,
    user_id       TEXT NOT NULL REFERENCES users (user_id) ON DELETE CASCADE,
    client_id     TEXT NOT NULL REFERENCES mcp_oauth_clients (client_id) ON DELETE CASCADE,
    scope         TEXT NOT NULL DEFAULT '',
    token_version INTEGER NOT NULL,
    created_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    last_used_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS idx_mcp_oauth_grants_user_id ON mcp_oauth_grants (user_id);
CREATE INDEX IF NOT EXISTS idx_mcp_oauth_grants_client_id ON mcp_oauth_grants (client_id);

-- Refresh tokens, hashed. Each use replaces the token; a replaced one still
-- works for a short grace period (two agents sharing one login refreshing at
-- once), and presenting it after that revokes the whole grant.
CREATE TABLE IF NOT EXISTS mcp_oauth_refresh_tokens (
    token_hash  TEXT PRIMARY KEY,
    grant_id    TEXT NOT NULL REFERENCES mcp_oauth_grants (id) ON DELETE CASCADE,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    replaced_at TIMESTAMPTZ
);
CREATE INDEX IF NOT EXISTS idx_mcp_oauth_refresh_tokens_grant_id ON mcp_oauth_refresh_tokens (grant_id);
