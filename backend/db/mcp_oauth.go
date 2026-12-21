package db

import (
	"database/sql"
	"errors"
	"sync/atomic"
	"time"

	"github.com/lib/pq"
)

// MCP OAuth: the clients agents register, the authorization requests the
// person approves in the browser, and the grants and refresh tokens that keep
// an agent connected (see package mcpauth).

// MCPOAuthClient is a client registered through dynamic client registration.
type MCPOAuthClient struct {
	ClientID     string
	ClientName   string
	RedirectURIs []string
	CreatedAt    time.Time
}

// InsertMCPOAuthClient stores a newly registered client.
func InsertMCPOAuthClient(c MCPOAuthClient) error {
	_, err := DB.Exec(`
		INSERT INTO mcp_oauth_clients (client_id, client_name, redirect_uris)
		VALUES ($1, $2, $3)
	`, c.ClientID, c.ClientName, pq.Array(c.RedirectURIs))
	return err
}

// EnsureMCPOAuthClient stores or updates a client the server defines itself
// (a first-party client such as the browser extension), so that its name and
// redirect URIs follow the configuration. A row nobody has approved yet has
// its registration time renewed, which keeps CleanupMCPOAuth's sweep of
// unapproved registrations from removing a client that is in use.
func EnsureMCPOAuthClient(c MCPOAuthClient) error {
	_, err := DB.Exec(`
		INSERT INTO mcp_oauth_clients (client_id, client_name, redirect_uris)
		VALUES ($1, $2, $3)
		ON CONFLICT (client_id) DO UPDATE
		SET client_name = EXCLUDED.client_name,
		    redirect_uris = EXCLUDED.redirect_uris,
		    created_at = CASE WHEN mcp_oauth_clients.approved_at IS NULL THEN now() ELSE mcp_oauth_clients.created_at END
	`, c.ClientID, c.ClientName, pq.Array(c.RedirectURIs))
	return err
}

// GetMCPOAuthClient returns the client, or (nil, nil) when there is none.
func GetMCPOAuthClient(clientID string) (*MCPOAuthClient, error) {
	var c MCPOAuthClient
	err := DB.QueryRow(`
		SELECT client_id, client_name, redirect_uris, created_at
		FROM mcp_oauth_clients WHERE client_id = $1
	`, clientID).Scan(&c.ClientID, &c.ClientName, pq.Array(&c.RedirectURIs), &c.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &c, nil
}

// MCPOAuthRequest is one authorization request, from the agent's redirect to
// the exchange of its code.
type MCPOAuthRequest struct {
	ID            string
	ClientID      string
	ClientName    string
	RedirectURI   string
	CodeChallenge string
	State         string
	Scope         string
	UserID        string
	// TokenVersion is the account's session generation when it was approved.
	TokenVersion int
	ExpiresAt    time.Time
}

// InsertMCPOAuthRequest stores a request awaiting the person's decision.
func InsertMCPOAuthRequest(r MCPOAuthRequest) error {
	_, err := DB.Exec(`
		INSERT INTO mcp_oauth_requests (id, client_id, redirect_uri, code_challenge, state, scope, expires_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7)
	`, r.ID, r.ClientID, r.RedirectURI, r.CodeChallenge, r.State, r.Scope, r.ExpiresAt)
	return err
}

// GetPendingMCPOAuthRequest returns a request nobody has decided on yet and
// that has not expired, with its client's name, or (nil, nil).
func GetPendingMCPOAuthRequest(id string) (*MCPOAuthRequest, error) {
	var r MCPOAuthRequest
	err := DB.QueryRow(`
		SELECT r.id, r.client_id, c.client_name, r.redirect_uri, r.code_challenge, r.state, r.scope, r.expires_at
		FROM mcp_oauth_requests r
		JOIN mcp_oauth_clients c ON c.client_id = r.client_id
		WHERE r.id = $1 AND r.code_hash IS NULL AND r.expires_at > now()
	`, id).Scan(&r.ID, &r.ClientID, &r.ClientName, &r.RedirectURI, &r.CodeChallenge, &r.State, &r.Scope, &r.ExpiresAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &r, nil
}

// ApproveMCPOAuthRequest attaches the approving account and the hash of the
// code handed to the agent, and shortens the request's life to codeTTL. It
// returns the request, or (nil, nil) when it was already decided or has
// expired: a request is approved at most once.
func ApproveMCPOAuthRequest(id, userID string, tokenVersion int, codeHash string, codeTTL time.Duration) (*MCPOAuthRequest, error) {
	var r MCPOAuthRequest
	err := DB.QueryRow(`
		UPDATE mcp_oauth_requests
		SET user_id = $2, token_version = $3, code_hash = $4, expires_at = now() + make_interval(secs => $5)
		WHERE id = $1 AND code_hash IS NULL AND expires_at > now()
		RETURNING id, client_id, redirect_uri, state, scope
	`, id, userID, tokenVersion, codeHash, codeTTL.Seconds()).Scan(&r.ID, &r.ClientID, &r.RedirectURI, &r.State, &r.Scope)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	r.UserID = userID
	r.TokenVersion = tokenVersion
	return &r, nil
}

// DeleteMCPOAuthRequest drops an undecided request (the person declined) and
// returns it, or (nil, nil) when there was none to decline.
func DeleteMCPOAuthRequest(id string) (*MCPOAuthRequest, error) {
	var r MCPOAuthRequest
	err := DB.QueryRow(`
		DELETE FROM mcp_oauth_requests
		WHERE id = $1 AND code_hash IS NULL AND expires_at > now()
		RETURNING id, client_id, redirect_uri, state
	`, id).Scan(&r.ID, &r.ClientID, &r.RedirectURI, &r.State)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &r, nil
}

// ConsumeMCPOAuthCode deletes the approved request a code belongs to and
// returns it, or (nil, nil) for an unknown, used or expired code: a code is
// exchanged at most once.
func ConsumeMCPOAuthCode(codeHash string) (*MCPOAuthRequest, error) {
	var r MCPOAuthRequest
	var userID sql.NullString
	var tokenVersion sql.NullInt64
	err := DB.QueryRow(`
		DELETE FROM mcp_oauth_requests
		WHERE code_hash = $1
		RETURNING id, client_id, redirect_uri, code_challenge, scope, user_id, token_version, expires_at
	`, codeHash).Scan(&r.ID, &r.ClientID, &r.RedirectURI, &r.CodeChallenge, &r.Scope, &userID, &tokenVersion, &r.ExpiresAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !userID.Valid || !tokenVersion.Valid || !r.ExpiresAt.After(time.Now()) {
		return nil, nil
	}
	r.UserID = userID.String
	r.TokenVersion = int(tokenVersion.Int64)
	return &r, nil
}

// MCPOAuthGrant is a connected app, as settings lists it.
type MCPOAuthGrant struct {
	ID         string    `json:"id"`
	ClientName string    `json:"client_name"`
	Scope      string    `json:"scope"`
	CreatedAt  time.Time `json:"created_at"`
	LastUsedAt time.Time `json:"last_used_at"`
}

// CreateMCPOAuthGrant records an approved app and its first refresh token.
func CreateMCPOAuthGrant(id, userID, clientID, scope string, tokenVersion int, refreshHash string) error {
	tx, err := DB.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.Exec(`
		INSERT INTO mcp_oauth_grants (id, user_id, client_id, scope, token_version)
		VALUES ($1, $2, $3, $4, $5)
	`, id, userID, clientID, scope, tokenVersion); err != nil {
		return err
	}
	if _, err := tx.Exec(`
		INSERT INTO mcp_oauth_refresh_tokens (token_hash, grant_id) VALUES ($1, $2)
	`, refreshHash, id); err != nil {
		return err
	}
	if _, err := tx.Exec(`
		UPDATE mcp_oauth_clients SET approved_at = COALESCE(approved_at, now()) WHERE client_id = $1
	`, clientID); err != nil {
		return err
	}
	return tx.Commit()
}

// MCPRefreshLookup is what a presented refresh token resolves to.
type MCPRefreshLookup struct {
	GrantID      string
	ClientID     string
	UserID       string
	Scope        string
	ReplacedAt   *time.Time
	GrantCreated time.Time
	LastUsedAt   time.Time
	// GrantVersion is the token_version the grant was made under;
	// UserVersion the account's current one. They differ once the person
	// signed out everywhere.
	GrantVersion int
	UserVersion  int
	UserStatus   string
}

// LookupMCPRefreshToken resolves a refresh token hash, or (nil, nil) when it
// is unknown.
func LookupMCPRefreshToken(tokenHash string) (*MCPRefreshLookup, error) {
	var l MCPRefreshLookup
	err := DB.QueryRow(`
		SELECT g.id, g.client_id, g.user_id, g.scope, t.replaced_at, g.created_at, g.last_used_at,
		       g.token_version, u.token_version, u.status
		FROM mcp_oauth_refresh_tokens t
		JOIN mcp_oauth_grants g ON g.id = t.grant_id
		JOIN users u ON u.user_id = g.user_id
		WHERE t.token_hash = $1
	`, tokenHash).Scan(&l.GrantID, &l.ClientID, &l.UserID, &l.Scope, &l.ReplacedAt, &l.GrantCreated, &l.LastUsedAt,
		&l.GrantVersion, &l.UserVersion, &l.UserStatus)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &l, nil
}

// RotateMCPRefreshToken marks the presented token replaced (keeping the time
// of its first replacement), stores its successor, notes the grant as used,
// and forgets tokens replaced longer than keepReplaced ago.
func RotateMCPRefreshToken(grantID, oldHash, newHash string, keepReplaced time.Duration) error {
	tx, err := DB.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.Exec(`
		UPDATE mcp_oauth_refresh_tokens SET replaced_at = COALESCE(replaced_at, now())
		WHERE token_hash = $1 AND grant_id = $2
	`, oldHash, grantID); err != nil {
		return err
	}
	if _, err := tx.Exec(`
		INSERT INTO mcp_oauth_refresh_tokens (token_hash, grant_id) VALUES ($1, $2)
	`, newHash, grantID); err != nil {
		return err
	}
	if _, err := tx.Exec(`UPDATE mcp_oauth_grants SET last_used_at = now() WHERE id = $1`, grantID); err != nil {
		return err
	}
	if _, err := tx.Exec(`
		DELETE FROM mcp_oauth_refresh_tokens
		WHERE grant_id = $1 AND replaced_at < now() - make_interval(secs => $2)
	`, grantID, keepReplaced.Seconds()); err != nil {
		return err
	}
	return tx.Commit()
}

// OAuthGrantAccess is what an access token's grant resolves to on a request.
type OAuthGrantAccess struct {
	UserID       string
	Scope        string
	GrantVersion int
	UserVersion  int
	UserStatus   string
}

// LookupOAuthGrantAccess reads a grant with its account's current token
// generation and status, uncached, or (nil, nil) when the grant is gone.
func LookupOAuthGrantAccess(grantID string) (*OAuthGrantAccess, error) {
	var g OAuthGrantAccess
	err := DB.QueryRow(`
		SELECT g.user_id, g.scope, g.token_version, u.token_version, u.status
		FROM mcp_oauth_grants g
		JOIN users u ON u.user_id = g.user_id
		WHERE g.id = $1
	`, grantID).Scan(&g.UserID, &g.Scope, &g.GrantVersion, &g.UserVersion, &g.UserStatus)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &g, nil
}

// MCPOAuthGrantActive reports whether the grant an access token names still
// exists for that account.
func MCPOAuthGrantActive(grantID, userID string) (bool, error) {
	var ok bool
	err := DB.QueryRow(`
		SELECT EXISTS (SELECT 1 FROM mcp_oauth_grants WHERE id = $1 AND user_id = $2)
	`, grantID, userID).Scan(&ok)
	return ok, err
}

// DeleteMCPOAuthGrantByID ends a grant whatever account holds it (a reused
// refresh token, an expired grant).
func DeleteMCPOAuthGrantByID(id string) error {
	_, err := DB.Exec(`DELETE FROM mcp_oauth_grants WHERE id = $1`, id)
	return err
}

// ListMCPOAuthGrants lists the apps the account has connected with one scope
// (the agents, or the browsers the extension signed in from), newest first.
func ListMCPOAuthGrants(userID, scope string) ([]MCPOAuthGrant, error) {
	rows, err := DB.Query(`
		SELECT g.id, c.client_name, g.scope, g.created_at, g.last_used_at
		FROM mcp_oauth_grants g
		JOIN mcp_oauth_clients c ON c.client_id = g.client_id
		WHERE g.user_id = $1 AND g.scope = $2
		ORDER BY g.created_at DESC
	`, userID, scope)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []MCPOAuthGrant{}
	for rows.Next() {
		var g MCPOAuthGrant
		if err := rows.Scan(&g.ID, &g.ClientName, &g.Scope, &g.CreatedAt, &g.LastUsedAt); err != nil {
			return nil, err
		}
		out = append(out, g)
	}
	return out, rows.Err()
}

// ErrMCPOAuthGrantNotFound is DeleteMCPOAuthGrant's answer for a grant the
// account does not hold.
var ErrMCPOAuthGrantNotFound = errors.New("connected app not found")

// DeleteMCPOAuthGrant revokes one of the account's connected apps.
func DeleteMCPOAuthGrant(id, userID string) error {
	res, err := DB.Exec(`DELETE FROM mcp_oauth_grants WHERE id = $1 AND user_id = $2`, id, userID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrMCPOAuthGrantNotFound
	}
	return nil
}

// DeleteMCPOAuthGrantsForUser revokes every connected app of the account and
// returns how many there were. Bumping token_version already stops them;
// deleting them as well keeps settings from listing dead connections.
func DeleteMCPOAuthGrantsForUser(userID string) (int64, error) {
	res, err := DB.Exec(`DELETE FROM mcp_oauth_grants WHERE user_id = $1`, userID)
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	return n, nil
}

// lastMCPOAuthCleanup is when this process last swept (unix seconds).
var lastMCPOAuthCleanup atomic.Int64

// CleanupMCPOAuth removes expired authorization requests, grants past
// maxAge or idle past idle, and clients nobody ever approved within
// unusedClientAge of registering (anyone may register one). At most once a minute per process:
// registrations and authorizations call it.
func CleanupMCPOAuth(maxAge, idle, unusedClientAge time.Duration) {
	now := time.Now().Unix()
	last := lastMCPOAuthCleanup.Load()
	if now-last < 60 || !lastMCPOAuthCleanup.CompareAndSwap(last, now) {
		return
	}
	_, _ = DB.Exec(`DELETE FROM mcp_oauth_requests WHERE expires_at < now()`)
	_, _ = DB.Exec(`
		DELETE FROM mcp_oauth_grants
		WHERE created_at < now() - make_interval(secs => $1)
		   OR last_used_at < now() - make_interval(secs => $2)
	`, maxAge.Seconds(), idle.Seconds())
	_, _ = DB.Exec(`
		DELETE FROM mcp_oauth_clients c
		WHERE c.approved_at IS NULL
		  AND c.created_at < now() - make_interval(secs => $1)
		  AND NOT EXISTS (SELECT 1 FROM mcp_oauth_requests r WHERE r.client_id = c.client_id)
	`, unusedClientAge.Seconds())
}
