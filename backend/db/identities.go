package db

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base32"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"os"
	"strings"
	"time"

	"github.com/lib/pq"
)

// ProviderOIDC is the generic OpenID Connect provider (auth/oidc.go). The
// providers user_identities accepts are listed by its CHECK constraint.
const ProviderOIDC = "oidc"

var (
	// ErrProviderAlreadyLinked is returned when an account already has an
	// identity for the provider being linked (one per provider per account).
	ErrProviderAlreadyLinked = errors.New("account already has an identity for this provider")
	// ErrIdentityInUse is returned when the identity being linked already
	// signs in to a different account.
	ErrIdentityInUse = errors.New("identity already belongs to another account")
	// ErrLastIdentity is returned when unlinking would leave the account with
	// no way to sign in.
	ErrLastIdentity = errors.New("cannot remove the last sign-in method")
	// ErrIdentityNotFound is returned when the account has no identity for the
	// provider being unlinked.
	ErrIdentityNotFound = errors.New("identity not found")
	// ErrEmailNotVerified is returned when a notification address is not one
	// of the account's verified identity addresses.
	ErrEmailNotVerified = errors.New("email is not a verified address of this account")
)

// Identity is one way of signing in to an account.
type Identity struct {
	Provider      string     `json:"provider"`
	Subject       string     `json:"-"`
	UserID        string     `json:"-"`
	Login         string     `json:"login"`
	Email         string     `json:"email"`
	EmailVerified bool       `json:"email_verified"`
	CreatedAt     time.Time  `json:"linked_at"`
	LastLoginAt   *time.Time `json:"last_login_at,omitempty"`
}

// AccountEmail is the account's notification address and consent.
type AccountEmail struct {
	Email         string `json:"email"`
	EmailVerified bool   `json:"email_verified"`
	EmailSource   string `json:"email_source"`
	NotifyOptIn   bool   `json:"notify_opt_in"`
}

// NormalizeEmail lowercases and trims an address for comparison and storage.
func NormalizeEmail(email string) string {
	return strings.ToLower(strings.TrimSpace(email))
}

// FindUserByIdentity returns the user_id the identity signs in to, or "" when
// the identity is unknown.
func FindUserByIdentity(provider, subject string) (string, error) {
	var userID string
	err := DB.QueryRow(
		`SELECT user_id FROM user_identities WHERE provider = $1 AND subject = $2`,
		provider, subject,
	).Scan(&userID)
	if err == sql.ErrNoRows {
		return "", nil
	}
	return userID, err
}

// FindUserByVerifiedEmail returns the account that already holds email as a
// verified address (its notification address or a linked identity's), or ""
// when none does. Used to stop a second account from being created silently
// for someone who already has one under another provider.
func FindUserByVerifiedEmail(email string) (string, error) {
	email = NormalizeEmail(email)
	if email == "" {
		return "", nil
	}
	var userID string
	err := DB.QueryRow(`
		SELECT user_id FROM (
			SELECT user_id, 0 AS rank FROM user_identities
			WHERE email_verified AND lower(email) = $1
			UNION ALL
			SELECT user_id, 1 AS rank FROM users
			WHERE email_verified AND lower(email) = $1
		) m
		ORDER BY rank
		LIMIT 1`, email,
	).Scan(&userID)
	if err == sql.ErrNoRows {
		return "", nil
	}
	return userID, err
}

// NewOpaqueUserID returns a fresh account key for an account whose provider
// offers no stable, human-readable handle to use instead.
func NewOpaqueUserID() (string, error) {
	b := make([]byte, 10)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return "u_" + strings.ToLower(base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(b)), nil
}

// ErrEmptyUserID refuses to create an account with no key: nothing could
// sign in to it or address it.
var ErrEmptyUserID = errors.New("user id is empty")

// ErrReservedUserID refuses to create an account under a key the code treats
// specially (see IsReservedUserID).
var ErrReservedUserID = errors.New("user id is reserved")

// reservedUserIDs are account keys with a meaning of their own: the
// single-user install's account (SingleUserID, exempt from the storage
// limit), the AI usage ledger's "system" row, and names that read as the
// service itself in lists and notifications. Compared case-insensitively.
var reservedUserIDs = map[string]bool{
	SingleUserID:    true, // "owner"
	"system":        true,
	"unattributed":  true,
	"admin":         true,
	"administrator": true,
	"root":          true,
	"amberglow":     true,
	"anonymous":     true,
	"support":       true,
	"security":      true,
}

// IsReservedUserID reports whether a new account may never get userID as its
// key. Accounts that already hold such a key keep it; the single-user account
// is created by its own path (UpsertUser), never by a sign-in provider.
func IsReservedUserID(userID string) bool {
	return reservedUserIDs[strings.ToLower(strings.TrimSpace(userID))]
}

// UserIDTaken reports whether an account row already uses userID.
func UserIDTaken(userID string) (bool, error) {
	var exists bool
	err := DB.QueryRow(`SELECT EXISTS (SELECT 1 FROM users WHERE user_id = $1)`, userID).Scan(&exists)
	return exists, err
}

// randomTokenVersion is a token generation for a new account, in 1 to 2^30
// so bumps never overflow the column.
func randomTokenVersion() (int, error) {
	var b [4]byte
	if _, err := rand.Read(b[:]); err != nil {
		return 0, err
	}
	return int(binary.BigEndian.Uint32(b[:])>>2) + 1, nil
}

// CreateUserWithIdentity inserts a new account and its first identity in one
// transaction. ok is false when userID was taken in the meantime, so the
// caller can retry under another key.
func CreateUserWithIdentity(userID, username, avatarURL string, approved bool, ident Identity) (ok bool, err error) {
	return CreateUserWithIdentityFrom(userID, username, avatarURL, approved, ident, SignupAddress{})
}

// SignupAddress is the client address a new account is created from, for a
// cap on how many accounts one address creates in SignupAddressWindow.
type SignupAddress struct {
	// Key is the address as rate limits key it (middleware.ClientIP: an
	// IPv6 address reduced to its /64). Stored only as a keyed hash.
	Key string
	// Max is how many accounts Key may create in the window; 0 is no cap.
	Max int
}

// SignupAddressWindow is the window SignupAddress.Max counts over.
const SignupAddressWindow = 24 * time.Hour

// ErrSignupAddressLimit refuses an account past its address's cap.
var ErrSignupAddressLimit = errors.New("too many new accounts from this address today")

// signupAddressHash is the stored form of an address key: keyed, so the
// table does not hold addresses that could be read back.
func signupAddressHash(key string) string {
	m := hmac.New(sha256.New, []byte(os.Getenv("JWT_SECRET")))
	m.Write([]byte("signup-address-v1\x00" + key))
	return hex.EncodeToString(m.Sum(nil))
}

// claimSignupAddress counts one new account against addr inside tx, or
// returns ErrSignupAddressLimit when its window is full. Counting takes a
// lock per address, so concurrent sign-ups from it (on any replica) cannot
// pass the cap together; the row goes with the account's transaction.
func claimSignupAddress(tx *sql.Tx, addr SignupAddress) error {
	if addr.Max <= 0 || addr.Key == "" {
		return nil
	}
	h := signupAddressHash(addr.Key)
	if _, err := tx.Exec(`SELECT pg_advisory_xact_lock(hashtext($1))`, "signup_address:"+h); err != nil {
		return err
	}
	window := SignupAddressWindow.Seconds()
	if _, err := tx.Exec(`DELETE FROM signup_addresses WHERE created_at <= NOW() - make_interval(secs => $1)`, window); err != nil {
		return err
	}
	var n int
	if err := tx.QueryRow(`SELECT COUNT(*) FROM signup_addresses WHERE address_hash = $1
		AND created_at > NOW() - make_interval(secs => $2)`, h, window).Scan(&n); err != nil {
		return err
	}
	if n >= addr.Max {
		return ErrSignupAddressLimit
	}
	_, err := tx.Exec(`INSERT INTO signup_addresses (address_hash) VALUES ($1)`, h)
	return err
}

// CreateUserWithIdentityFrom is CreateUserWithIdentity for a sign-up from
// addr: past addr's cap it creates nothing and returns ErrSignupAddressLimit.
func CreateUserWithIdentityFrom(userID, username, avatarURL string, approved bool, ident Identity, addr SignupAddress) (ok bool, err error) {
	if userID == "" {
		return false, ErrEmptyUserID
	}
	if IsReservedUserID(userID) {
		return false, ErrReservedUserID
	}
	status := UserStatusPending
	if approved {
		status = UserStatusApproved
	}
	tx, err := DB.Begin()
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback() }()

	// A new account starts on a random token generation, not 0: an account
	// deleted and created again under the same id (a provider login) must
	// not accept tokens minted for the one before it.
	tv, err := randomTokenVersion()
	if err != nil {
		return false, err
	}
	res, err := tx.Exec(`
		INSERT INTO users (user_id, username, status, avatar_url, approved_at, token_version)
		VALUES ($1, $2, $3, $4, CASE WHEN $3 = 'approved' THEN NOW() ELSE NULL END, $5)
		ON CONFLICT (user_id) DO NOTHING`,
		userID, username, status, avatarURL, tv,
	)
	if err != nil {
		return false, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return false, nil
	}
	ident.UserID = userID
	if err := insertIdentity(tx, ident); err != nil {
		return false, err
	}
	if err := claimSignupAddress(tx, addr); err != nil {
		return false, err
	}
	key := markKey()
	if err := carryDeletedAccountSpend(tx, userID, []string{
		identityHashFor(key, ident.Provider, ident.Subject), legacyUserHash(key, userID),
	}); err != nil {
		return false, err
	}
	return true, tx.Commit()
}

// LinkIdentity attaches ident to userID. Linking an identity that is already
// on the same account is a no-op.
func LinkIdentity(userID string, ident Identity) error {
	owner, err := FindUserByIdentity(ident.Provider, ident.Subject)
	if err != nil {
		return err
	}
	if owner == userID {
		return nil
	}
	if owner != "" {
		return ErrIdentityInUse
	}
	ident.UserID = userID
	return insertIdentity(DB, ident)
}

type execer interface {
	Exec(query string, args ...any) (sql.Result, error)
}

func insertIdentity(x execer, ident Identity) error {
	_, err := x.Exec(`
		INSERT INTO user_identities (provider, subject, user_id, login, email, email_verified, last_login_at)
		VALUES ($1, $2, $3, $4, $5, $6, NOW())`,
		ident.Provider, ident.Subject, ident.UserID, ident.Login, NormalizeEmail(ident.Email), ident.EmailVerified,
	)
	var pqErr *pq.Error
	if errors.As(err, &pqErr) && pqErr.Code == "23505" {
		if pqErr.Constraint == "idx_user_identities_user_provider" {
			return ErrProviderAlreadyLinked
		}
		return ErrIdentityInUse
	}
	return err
}

// RecordIdentitySignIn refreshes what the provider reported about the
// identity at this sign-in (its handle and address) and the account's
// username. It also fills the notification address from a verified identity
// address when the account has none yet. RecordSignIn handles the rest of
// the profile (display name, avatar, last seen). Failures here never block a
// sign-in, so it returns the first error only for logging.
func RecordIdentitySignIn(userID string, ident Identity, username string) error {
	var firstErr error
	keep := func(err error) {
		if err != nil && firstErr == nil {
			firstErr = err
		}
	}
	_, err := DB.Exec(`
		UPDATE user_identities
		SET login = $3, email = $4, email_verified = $5, last_login_at = NOW()
		WHERE provider = $1 AND subject = $2`,
		ident.Provider, ident.Subject, ident.Login, NormalizeEmail(ident.Email), ident.EmailVerified,
	)
	keep(err)
	// The name follows the account's first sign-in method only (or fills an
	// empty one), so signing in with a second provider does not rename the
	// account in every collaborator's list.
	_, err = DB.Exec(`
		UPDATE users
		SET username = CASE
		        WHEN $2 = '' THEN username
		        WHEN username = '' THEN $2
		        WHEN (SELECT provider = $3 AND subject = $4 FROM user_identities
		              WHERE user_id = $1 ORDER BY created_at ASC LIMIT 1) THEN $2
		        ELSE username END
		WHERE user_id = $1`,
		userID, username, ident.Provider, ident.Subject,
	)
	keep(err)
	if ident.EmailVerified && ident.Email != "" {
		_, err = DB.Exec(`
			UPDATE users
			SET email = $2, email_verified = TRUE, email_source = $3
			WHERE user_id = $1 AND email = ''`,
			userID, NormalizeEmail(ident.Email), ident.Provider,
		)
		keep(err)
	}
	return firstErr
}

// ListIdentities returns the account's sign-in methods, oldest first.
func ListIdentities(userID string) ([]Identity, error) {
	rows, err := DB.Query(`
		SELECT provider, subject, user_id, login, email, email_verified, created_at, last_login_at
		FROM user_identities
		WHERE user_id = $1
		ORDER BY created_at ASC`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Identity{}
	for rows.Next() {
		var i Identity
		if err := rows.Scan(&i.Provider, &i.Subject, &i.UserID, &i.Login, &i.Email, &i.EmailVerified, &i.CreatedAt, &i.LastLoginAt); err != nil {
			return nil, err
		}
		out = append(out, i)
	}
	return out, rows.Err()
}

// UnlinkIdentity removes the account's identity for provider, refusing to
// remove the last one. The count check and the delete are one statement, so
// two concurrent unlinks cannot both pass the check.
func UnlinkIdentity(userID, provider string) error {
	res, err := DB.Exec(`
		DELETE FROM user_identities
		WHERE user_id = $1 AND provider = $2
		  AND (SELECT COUNT(*) FROM user_identities WHERE user_id = $1) > 1`,
		userID, provider,
	)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n > 0 {
		return nil
	}
	var exists bool
	if err := DB.QueryRow(
		`SELECT EXISTS (SELECT 1 FROM user_identities WHERE user_id = $1 AND provider = $2)`,
		userID, provider,
	).Scan(&exists); err != nil {
		return err
	}
	if exists {
		return ErrLastIdentity
	}
	return ErrIdentityNotFound
}

// GetAccountEmail returns the account's notification address and consent.
func GetAccountEmail(userID string) (AccountEmail, error) {
	var e AccountEmail
	err := DB.QueryRow(`
		SELECT email, email_verified, email_source, notify_email_opt_in
		FROM users WHERE user_id = $1`, userID,
	).Scan(&e.Email, &e.EmailVerified, &e.EmailSource, &e.NotifyOptIn)
	if err == sql.ErrNoRows {
		return e, ErrUserNotFound
	}
	return e, err
}

// SetAccountEmail sets the notification address to one of the verified
// addresses of the account's linked identities ("" clears it) and records the
// notification consent.
func SetAccountEmail(userID, email string, optIn bool) error {
	email = NormalizeEmail(email)
	source := ""
	if email != "" {
		err := DB.QueryRow(`
			SELECT provider FROM user_identities
			WHERE user_id = $1 AND email_verified AND lower(email) = $2
			ORDER BY created_at ASC LIMIT 1`, userID, email,
		).Scan(&source)
		if err == sql.ErrNoRows {
			return ErrEmailNotVerified
		}
		if err != nil {
			return err
		}
	}
	res, err := DB.Exec(`
		UPDATE users
		SET email = $2, email_verified = $3, email_source = $4, notify_email_opt_in = $5
		WHERE user_id = $1`,
		userID, email, email != "", source, optIn && email != "",
	)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrUserNotFound
	}
	return nil
}

// FallbackAvatarURL, when a deployment sets it (from an init function), gives
// an avatar for an account that has none recorded, or "".
var FallbackAvatarURL func(userID string) string

// AvatarURLFor returns the avatar recorded at the account's last sign-in, or
// the deployment's fallback (FallbackAvatarURL) when none is recorded.
func AvatarURLFor(userID string) string {
	var url string
	_ = DB.QueryRow(`SELECT avatar_url FROM users WHERE user_id = $1`, userID).Scan(&url)
	if url == "" && FallbackAvatarURL != nil {
		url = FallbackAvatarURL(userID)
	}
	return url
}

// PendingLink is an identity waiting to be linked to the existing account
// that already holds its verified address.
type PendingLink struct {
	Token        string
	Identity     Identity
	Name         string
	AvatarURL    string
	TargetUserID string
}

// SavePendingLink stores an identity to be linked once the person signs in to
// target with a method it already has.
func SavePendingLink(token string, ident Identity, name, avatarURL, targetUserID string, ttl time.Duration) error {
	_, _ = DB.Exec(`DELETE FROM pending_identity_links WHERE expires_at < NOW()`)
	_, err := DB.Exec(`
		INSERT INTO pending_identity_links (token, provider, subject, login, name, avatar_url, email, target_user_id, expires_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)`,
		token, ident.Provider, ident.Subject, ident.Login, name, avatarURL,
		NormalizeEmail(ident.Email), targetUserID, time.Now().Add(ttl),
	)
	return err
}

// GetPendingLink returns an unexpired pending link, or nil.
func GetPendingLink(token string) (*PendingLink, error) {
	if token == "" {
		return nil, nil
	}
	var p PendingLink
	err := DB.QueryRow(`
		SELECT token, provider, subject, login, name, avatar_url, email, target_user_id
		FROM pending_identity_links
		WHERE token = $1 AND expires_at > NOW()`, token,
	).Scan(&p.Token, &p.Identity.Provider, &p.Identity.Subject, &p.Identity.Login,
		&p.Name, &p.AvatarURL, &p.Identity.Email, &p.TargetUserID)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	// Only verified addresses ever create a pending link.
	p.Identity.EmailVerified = true
	return &p, nil
}

// DeletePendingLink removes a pending link once it is used or abandoned.
func DeletePendingLink(token string) {
	_, _ = DB.Exec(`DELETE FROM pending_identity_links WHERE token = $1`, token)
}

// UsersWithVerifiedEmail returns the accounts with a sign-in identity whose
// verified address is one of emails (already normalized), as that identity
// last reported it at a sign-in since since. An address is only as current
// as the identity's last sign-in: the provider may have given it to someone
// else since, so an old one does not count.
func UsersWithVerifiedEmail(emails []string, since time.Time) ([]string, error) {
	rows, err := DB.Query(`
		SELECT DISTINCT user_id FROM user_identities
		WHERE email_verified AND email = ANY($1) AND last_login_at >= $2
	`, pq.Array(emails), since)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}
