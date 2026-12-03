package db

import "time"

// OAuthState is what a sign-in flow carries from its start to its callback.
type OAuthState struct {
	Provider     string
	RedirectPath string
	InviteToken  string
	// OIDCNonce binds the ID token to this flow (OpenID Connect providers).
	OIDCNonce string
	// PKCEVerifier is the code_verifier whose challenge went to the provider.
	PKCEVerifier string
	// LinkUserID is set when a signed-in account is connecting another
	// sign-in method; the callback links the identity to it.
	LinkUserID string
	// PendingLink is set when the person is signing in to an existing account
	// to complete a pending identity link.
	PendingLink string
}

// SaveOAuthState stores the flow data under nonce until expiresAt.
func SaveOAuthState(nonce string, st OAuthState, expiresAt time.Time) error {
	_, err := DB.Exec(`
		INSERT INTO oauth_states
			(nonce, redirect_path, invite_token, provider, oidc_nonce, pkce_verifier, link_user_id, pending_link, expires_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
		ON CONFLICT (nonce) DO UPDATE SET
			redirect_path = $2, invite_token = $3, provider = $4, oidc_nonce = $5,
			pkce_verifier = $6, link_user_id = $7, pending_link = $8, expires_at = $9`,
		nonce, st.RedirectPath, st.InviteToken, st.Provider, st.OIDCNonce,
		st.PKCEVerifier, st.LinkUserID, st.PendingLink, expiresAt,
	)
	return err
}

// ConsumeOAuthState atomically deletes the entry and returns it. ok is false
// when the nonce is unknown or expired.
func ConsumeOAuthState(nonce string) (st OAuthState, ok bool) {
	if nonce == "" {
		return st, false
	}
	var expiresAt time.Time
	err := DB.QueryRow(`
		DELETE FROM oauth_states WHERE nonce = $1
		RETURNING redirect_path, COALESCE(invite_token, ''), provider, oidc_nonce,
		          pkce_verifier, link_user_id, pending_link, expires_at`,
		nonce,
	).Scan(&st.RedirectPath, &st.InviteToken, &st.Provider, &st.OIDCNonce,
		&st.PKCEVerifier, &st.LinkUserID, &st.PendingLink, &expiresAt)
	if err != nil {
		return OAuthState{}, false
	}
	if time.Now().After(expiresAt) {
		return OAuthState{}, false
	}
	return st, true
}

// CleanupExpiredOAuthStates removes expired entries.
func CleanupExpiredOAuthStates() {
	_, _ = DB.Exec(`DELETE FROM oauth_states WHERE expires_at < NOW()`)
}
