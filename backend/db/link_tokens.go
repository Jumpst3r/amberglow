package db

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/Jumpst3r/amberglow/backend/logging"
)

// Link tokens are the secrets in links people hand on: collection and
// conversation share links, bibliography feed URLs and signup invite links.
// None is stored as issued. Each row keeps the SHA-256 of its token
// (token_hash), which is what a link is looked up by, so reading the table
// (a backup, a read-only role, an injected SELECT) yields no working link.
//
// Where the app shows a link again after creating it (a conversation's share
// menu, a feed's "copy link", the admin's invite list), the row also keeps the
// token sealed (token_sealed): AES-256-GCM under a key derived from
// JWT_SECRET, which the database does not hold. Collection share links are
// shown only when created, so they keep no recoverable copy.
//
// Rows from before this had the plaintext in token. They are still found
// (lookups fall back to it while token_hash is empty), and
// SealLegacyLinkTokens converts them at startup and clears the plaintext.

// HashLinkToken is the stored, looked-up form of a link token (hex SHA-256).
// Tokens carry 144 bits or more of randomness, so an unsalted hash is not
// open to guessing.
func HashLinkToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// Purposes bind a sealed token to the table it belongs to (GCM additional
// data), so a value copied into another table does not open.
const (
	linkPurposeConversationShare = "conversation_share_links"
	linkPurposeBibFeed           = "bib_feeds"
	linkPurposeInvite            = "invite_links"
)

const sealedLinkPrefix = "v1."

// linkSealKey derives the sealing key from JWT_SECRET, as markKey does for
// deleted-account marks. Nil when JWT_SECRET is unset.
func linkSealKey() []byte {
	secret := os.Getenv("JWT_SECRET")
	if secret == "" {
		return nil
	}
	m := hmac.New(sha256.New, []byte(secret))
	m.Write([]byte("amberglow link token seal v1"))
	return m.Sum(nil)
}

func linkAEAD() (cipher.AEAD, error) {
	key := linkSealKey()
	if key == nil {
		return nil, errors.New("JWT_SECRET is not set")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

// sealLinkToken encrypts token for storage. Without a key (JWT_SECRET unset)
// it returns NULL: the link works, but cannot be shown again.
func sealLinkToken(purpose, token string) sql.NullString {
	aead, err := linkAEAD()
	if err != nil {
		logging.Errorf("link tokens: cannot seal a %s token, it will not be shown again: %v", purpose, err)
		return sql.NullString{}
	}
	nonce := make([]byte, aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		logging.Errorf("link tokens: nonce: %v", err)
		return sql.NullString{}
	}
	out := aead.Seal(nonce, nonce, []byte(token), []byte(purpose))
	return sql.NullString{String: sealedLinkPrefix + base64.RawURLEncoding.EncodeToString(out), Valid: true}
}

// openLinkToken recovers a token for showing it again: from its sealed copy,
// or from a legacy row's plaintext. "" when neither is usable (a link
// created without a key, or sealed under a JWT_SECRET since replaced): the
// link still works for whoever holds it, but cannot be shown again.
func openLinkToken(purpose string, sealed, legacy sql.NullString) string {
	if legacy.Valid && legacy.String != "" {
		return legacy.String
	}
	if !sealed.Valid || !strings.HasPrefix(sealed.String, sealedLinkPrefix) {
		return ""
	}
	raw, err := base64.RawURLEncoding.DecodeString(strings.TrimPrefix(sealed.String, sealedLinkPrefix))
	if err != nil {
		return ""
	}
	aead, err := linkAEAD()
	if err != nil || len(raw) < aead.NonceSize() {
		return ""
	}
	plain, err := aead.Open(nil, raw[:aead.NonceSize()], raw[aead.NonceSize():], []byte(purpose))
	if err != nil {
		return ""
	}
	return string(plain)
}

// legacyLinkTable describes one table SealLegacyLinkTokens converts.
type legacyLinkTable struct {
	table, idColumn string
	// purpose is empty for a table whose links are never shown again: its
	// legacy plaintext is replaced by the hash alone.
	purpose string
}

var legacyLinkTables = []legacyLinkTable{
	{table: "collection_share_links", idColumn: "id"},
	{table: "conversation_share_links", idColumn: "id", purpose: linkPurposeConversationShare},
	{table: "bib_feeds", idColumn: "id", purpose: linkPurposeBibFeed},
	{table: "invite_links", idColumn: "id", purpose: linkPurposeInvite},
}

// SealLegacyLinkTokens converts rows that still hold their token as issued:
// it fills token_hash, seals the token where the link is shown again, and
// clears the plaintext. Rows are matched on their plaintext too, so a row
// changed meanwhile is left for the next run. Safe to run on every start and
// from several processes; a row it cannot seal (no JWT_SECRET) keeps its
// plaintext. It returns how many rows it converted.
func SealLegacyLinkTokens() (int, error) {
	if linkSealKey() == nil {
		return 0, errors.New("JWT_SECRET is not set")
	}
	total := 0
	for _, t := range legacyLinkTables {
		rows, err := DB.Query(fmt.Sprintf(`SELECT %s::text, token FROM %s WHERE token IS NOT NULL`, t.idColumn, t.table))
		if err != nil {
			return total, fmt.Errorf("%s: %w", t.table, err)
		}
		type legacy struct{ id, token string }
		var pending []legacy
		for rows.Next() {
			var l legacy
			if err := rows.Scan(&l.id, &l.token); err != nil {
				rows.Close()
				return total, fmt.Errorf("%s: %w", t.table, err)
			}
			pending = append(pending, l)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return total, fmt.Errorf("%s: %w", t.table, err)
		}
		for _, l := range pending {
			var sealed sql.NullString
			if t.purpose != "" {
				if sealed = sealLinkToken(t.purpose, l.token); !sealed.Valid {
					continue
				}
			}
			var err error
			if t.purpose != "" {
				_, err = DB.Exec(fmt.Sprintf(`UPDATE %s SET token_hash = $3, token_sealed = $4, token = NULL WHERE %s::text = $1 AND token = $2`, t.table, t.idColumn),
					l.id, l.token, HashLinkToken(l.token), sealed)
			} else {
				_, err = DB.Exec(fmt.Sprintf(`UPDATE %s SET token_hash = $3, token = NULL WHERE %s::text = $1 AND token = $2`, t.table, t.idColumn),
					l.id, l.token, HashLinkToken(l.token))
			}
			if err != nil {
				return total, fmt.Errorf("%s: %w", t.table, err)
			}
			total++
		}
	}
	return total, nil
}
