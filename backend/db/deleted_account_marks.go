package db

import (
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"os"

	"github.com/lib/pq"
)

// Deleting an account and signing up again must not reset what the person
// has spent of this month's AI credits, or free the place a sign-up cap gave
// them. So a deleted account leaves a mark (deleted_account_marks): keyed
// hashes of its sign-in identities, its spend this month, and its admission.
// A new account created with one of those identities carries the spend over,
// and a cap counts the admission until it leaves the cap's window. Marks
// expire at the end of the month, or a week after the admission if later.

// markKey derives the key for identity hashes from JWT_SECRET, so the hashes
// cannot be matched against a list of identities without the secret.
func markKey() []byte {
	m := hmac.New(sha256.New, []byte(os.Getenv("JWT_SECRET")))
	m.Write([]byte("deleted-account-mark-v1"))
	return m.Sum(nil)
}

func identityHash(key []byte, kind string, parts ...string) string {
	m := hmac.New(sha256.New, key)
	m.Write([]byte(kind))
	for _, p := range parts {
		m.Write([]byte{0})
		m.Write([]byte(p))
	}
	return hex.EncodeToString(m.Sum(nil))
}

// identityHashFor is the mark hash of one sign-in identity.
func identityHashFor(key []byte, provider, subject string) string {
	return identityHash(key, "identity", provider, subject)
}

// legacyUserHash is the mark hash of an account with no identity rows, keyed
// by its user id alone (accounts from before identities were recorded).
func legacyUserHash(key []byte, userID string) string {
	return identityHash(key, "user", userID)
}

// markExpirySQL is when a mark made now for users row u expires: the start
// of next month, or a week after its admission if that is later.
const markExpirySQL = `GREATEST(` + monthStartSQL + ` + interval '1 month',
	COALESCE(u.approved_at + interval '7 days', NOW()))`

// writeDeletedAccountMark records userID's mark inside the deletion's
// transaction, before its identities, usage and row go. It also purges
// expired marks.
func writeDeletedAccountMark(tx *sql.Tx, userID string) error {
	if _, err := tx.Exec(`DELETE FROM deleted_account_marks WHERE expires_at <= NOW()`); err != nil {
		return err
	}
	key := markKey()
	rows, err := tx.Query(`SELECT provider, subject FROM user_identities WHERE user_id = $1`, userID)
	if err != nil {
		return err
	}
	var hashes []string
	for rows.Next() {
		var provider, subject string
		if err := rows.Scan(&provider, &subject); err != nil {
			rows.Close()
			return err
		}
		hashes = append(hashes, identityHashFor(key, provider, subject))
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	if len(hashes) == 0 {
		hashes = append(hashes, legacyUserHash(key, userID))
	}
	_, err = tx.Exec(`
		INSERT INTO deleted_account_marks (identity_hashes, spent_micros, spent_month, approved_at, signup_source, expires_at)
		SELECT $1::text[],
			COALESCE((SELECT SUM(estimated_cost_micros) FROM ai_usage_events
				WHERE charged_user_id = u.user_id AND created_at >= `+monthStartSQL+`), 0)
			+ CASE WHEN u.carried_ai_spend_month = `+monthStartSQL+` THEN u.carried_ai_spend_micros ELSE 0 END,
			`+monthStartSQL+`, u.approved_at, u.signup_source,
			`+markExpirySQL+`
		FROM users u WHERE u.user_id = $2`,
		pq.Array(hashes), userID)
	return err
}

// carryDeletedAccountSpend gives a new account (userID, signing in with
// hashes) the spend this month of a deleted account it shares an identity
// with, inside its creation's transaction.
func carryDeletedAccountSpend(tx *sql.Tx, userID string, hashes []string) error {
	_, err := tx.Exec(`
		UPDATE users SET carried_ai_spend_micros = m.spent, carried_ai_spend_month = `+monthStartSQL+`
		FROM (SELECT COALESCE(MAX(spent_micros), 0) AS spent FROM deleted_account_marks
			WHERE identity_hashes && $2::text[] AND spent_month = `+monthStartSQL+` AND expires_at > NOW()) m
		WHERE users.user_id = $1 AND m.spent > 0`,
		userID, pq.Array(hashes))
	return err
}
