package auth

import (
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/logging"
)

// A new AMBERGLOW_PASSWORD must end what the old one let in: sessions, MCP
// tokens, extension and add-in keys, bibliography feed links. The owner's
// row keeps a salted, slow fingerprint of the password; a restart with a
// password that does not match it revokes all of these, as "sign out
// everywhere" does, and stores the new one. Without a stored fingerprint (an
// install from before it was kept, or an owner who has not signed in yet)
// the current one is stored and nothing is revoked.

const passwordFingerprintIter = 200_000

// currentPasswordFingerprint is the fingerprint of the configured password
// made at startup, stored on a first sign-in when the owner had no row then.
var currentPasswordFingerprint string

func newPasswordFingerprint(digest []byte) (string, error) {
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	return passwordFingerprintWith(digest, salt, passwordFingerprintIter)
}

func passwordFingerprintWith(digest, salt []byte, iter int) (string, error) {
	key, err := pbkdf2.Key(sha256.New, string(digest), salt, iter, 32)
	if err != nil {
		return "", err
	}
	return "pbkdf2-sha256$" + strconv.Itoa(iter) + "$" + base64.RawStdEncoding.EncodeToString(salt) + "$" + base64.RawStdEncoding.EncodeToString(key), nil
}

// passwordFingerprintMatches reports whether stored is a fingerprint of
// digest. A value it cannot read is no match.
func passwordFingerprintMatches(stored string, digest []byte) (bool, error) {
	parts := strings.Split(stored, "$")
	if len(parts) != 4 || parts[0] != "pbkdf2-sha256" {
		return false, fmt.Errorf("unreadable password fingerprint")
	}
	iter, err := strconv.Atoi(parts[1])
	if err != nil || iter < 1 || iter > 10_000_000 {
		return false, fmt.Errorf("unreadable password fingerprint")
	}
	salt, err := base64.RawStdEncoding.DecodeString(parts[2])
	if err != nil {
		return false, fmt.Errorf("unreadable password fingerprint")
	}
	got, err := passwordFingerprintWith(digest, salt, iter)
	if err != nil {
		return false, err
	}
	return subtle.ConstantTimeCompare([]byte(got), []byte(stored)) == 1, nil
}

// revokeOnPasswordChange compares the configured password with the owner's
// stored fingerprint and, when it changed, revokes every credential the old
// one could have issued. The new fingerprint is stored only once all of them
// are revoked, so a failure is retried at the next start.
func revokeOnPasswordChange() {
	currentPasswordFingerprint = ""
	if db.DB == nil || passwordDigest == nil {
		return
	}
	fp, err := newPasswordFingerprint(passwordDigest)
	if err != nil {
		logging.Errorf("auth: fingerprinting the password: %v", err)
		return
	}
	currentPasswordFingerprint = fp
	stored, err := db.PasswordFingerprint(OwnerID)
	if err != nil {
		logging.Errorf("auth: reading the stored password fingerprint: %v", err)
		return
	}
	if stored != "" {
		same, err := passwordFingerprintMatches(stored, passwordDigest)
		if err != nil {
			logging.Warnf("auth: %v; treating the password as changed", err)
		}
		if same {
			return
		}
		if err := revokeOwnerCredentials(); err != nil {
			logging.Errorf("auth: the password changed, but revoking what the old one issued failed: %v (retried at the next start)", err)
			return
		}
		logging.Warnf("auth: the password changed: signed out every session and revoked extension keys and bibliography links")
	}
	if err := db.SetPasswordFingerprint(OwnerID, fp, false); err != nil {
		logging.Errorf("auth: storing the password fingerprint: %v", err)
	}
}

// revokeOwnerCredentials ends the owner's sessions and MCP tokens and deletes
// their extension keys, bibliography feed links and connected MCP apps.
func revokeOwnerCredentials() error {
	if err := db.BumpTokenVersion(OwnerID); err != nil && !errors.Is(err, db.ErrUserNotFound) {
		return fmt.Errorf("token version: %w", err)
	}
	if _, err := db.DeleteExtensionTokensForUser(OwnerID); err != nil {
		return fmt.Errorf("extension keys: %w", err)
	}
	if _, err := db.DeleteBibFeedsForUser(OwnerID); err != nil {
		return fmt.Errorf("bibliography links: %w", err)
	}
	if _, err := db.DeleteMCPOAuthGrantsForUser(OwnerID); err != nil {
		return fmt.Errorf("connected MCP apps: %w", err)
	}
	return nil
}
