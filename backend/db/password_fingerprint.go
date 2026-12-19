package db

import (
	"database/sql"
	"errors"
)

// PasswordFingerprint is the stored fingerprint of the single-user password
// (see auth.initPassword), "" when none is stored or the account does not
// exist.
func PasswordFingerprint(userID string) (string, error) {
	var fp sql.NullString
	err := DB.QueryRow(`SELECT password_fingerprint FROM users WHERE user_id = $1`, userID).Scan(&fp)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return fp.String, err
}

// SetPasswordFingerprint stores the fingerprint of the current password. With
// onlyIfUnset it leaves a stored one alone. An account that does not exist is
// left as it is.
func SetPasswordFingerprint(userID, fp string, onlyIfUnset bool) error {
	q := `UPDATE users SET password_fingerprint = $2 WHERE user_id = $1`
	if onlyIfUnset {
		q += ` AND password_fingerprint IS NULL`
	}
	_, err := DB.Exec(q, userID, fp)
	return err
}
