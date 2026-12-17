package middleware

import (
	"os"
	"strings"
	"sync"
	"time"

	"github.com/Jumpst3r/amberglow/backend/db"
)

// AdminUsersEnv lists the admins, comma-separated. An entry is either
//
//   - provider:subject, a sign-in identity by the provider's immutable
//     account id (github:19805599, google:<sub>, oidc:<sub>): whichever
//     account that identity signs in to is an admin. The safe form.
//   - an account key (user_id), such as u_… or the login a GitHub account
//     was keyed by. It names an account that already exists: a new account
//     never gets a key that ADMIN_USERS lists (NamedInAdminUsers), so a
//     login someone registers later cannot pick up the entry.
const AdminUsersEnv = "ADMIN_USERS"

// AdminEntry is one ADMIN_USERS entry: an account key, or a provider and
// subject.
type AdminEntry struct {
	UserID   string
	Provider string
	Subject  string
}

// IsIdentity reports whether the entry names a sign-in identity.
func (e AdminEntry) IsIdentity() bool { return e.Provider != "" }

// AdminEntries parses ADMIN_USERS. Account keys never contain ":" (GitHub
// logins cannot, opaque keys are u_…), so a colon marks provider:subject.
func AdminEntries() []AdminEntry {
	var out []AdminEntry
	for _, raw := range strings.Split(os.Getenv(AdminUsersEnv), ",") {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			continue
		}
		if provider, subject, ok := strings.Cut(raw, ":"); ok {
			provider, subject = strings.ToLower(strings.TrimSpace(provider)), strings.TrimSpace(subject)
			if provider != "" && subject != "" {
				out = append(out, AdminEntry{Provider: provider, Subject: subject})
			}
			continue
		}
		out = append(out, AdminEntry{UserID: raw})
	}
	return out
}

// NamedInAdminUsers reports whether ADMIN_USERS lists userID as an account
// key (case-insensitively, as GitHub compares logins). Sign-in never gives a
// new account such a key, so that entry keeps naming the account that held
// the key when it was written.
func NamedInAdminUsers(userID string) bool {
	userID = strings.TrimSpace(userID)
	if userID == "" {
		return false
	}
	for _, e := range AdminEntries() {
		if !e.IsIdentity() && strings.EqualFold(e.UserID, userID) {
			return true
		}
	}
	return false
}

// IsAdminIdentity reports whether ADMIN_USERS lists the identity
// provider:subject.
func IsAdminIdentity(provider, subject string) bool {
	if provider == "" || subject == "" {
		return false
	}
	for _, e := range AdminEntries() {
		if e.IsIdentity() && e.Provider == strings.ToLower(provider) && e.Subject == subject {
			return true
		}
	}
	return false
}

// adminIdentityTTL bounds how long a replica trusts what an identity entry
// resolved to. The mapping changes only when the identity is linked,
// unlinked or its account deleted.
const adminIdentityTTL = time.Minute

type resolvedIdentity struct {
	userID string
	until  time.Time
}

var (
	adminIdentityMu    sync.Mutex
	adminIdentityCache = map[string]resolvedIdentity{}
)

// adminIdentityAccount is the account the identity signs in to, or "" (none,
// or the database could not say: fail closed).
func adminIdentityAccount(provider, subject string) string {
	if db.DB == nil {
		return ""
	}
	key := provider + ":" + subject
	now := time.Now()
	adminIdentityMu.Lock()
	if r, ok := adminIdentityCache[key]; ok && now.Before(r.until) {
		adminIdentityMu.Unlock()
		return r.userID
	}
	adminIdentityMu.Unlock()
	userID, err := db.FindUserByIdentity(provider, subject)
	if err != nil {
		return ""
	}
	adminIdentityMu.Lock()
	adminIdentityCache[key] = resolvedIdentity{userID: userID, until: now.Add(adminIdentityTTL)}
	adminIdentityMu.Unlock()
	return userID
}

// forgetAdminIdentities drops the cache, for tests.
func forgetAdminIdentities() {
	adminIdentityMu.Lock()
	adminIdentityCache = map[string]resolvedIdentity{}
	adminIdentityMu.Unlock()
}

// ResolveRole returns "admin" for an account ADMIN_USERS lists (by its key,
// or by one of its sign-in identities) or that GrantAdmin made one, and
// "user" otherwise. With neither, no one is an admin.
func ResolveRole(userID string) string {
	if strings.TrimSpace(userID) == "" {
		return "user"
	}
	if isGranted(userID) {
		return "admin"
	}
	for _, e := range AdminEntries() {
		if e.IsIdentity() {
			if adminIdentityAccount(e.Provider, e.Subject) == userID {
				return "admin"
			}
		} else if e.UserID == userID {
			return "admin"
		}
	}
	return "user"
}

// AdminUsernames lists the admins' account keys (ADMIN_USERS and
// GrantAdmin), for addressing admin notifications. An identity entry whose
// account does not exist yet is left out.
func AdminUsernames() []string {
	seen := map[string]bool{}
	var out []string
	add := func(id string) {
		if id != "" && !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	grantedMu.RLock()
	for id := range granted {
		add(id)
	}
	grantedMu.RUnlock()
	for _, e := range AdminEntries() {
		if e.IsIdentity() {
			add(adminIdentityAccount(e.Provider, e.Subject))
		} else {
			add(e.UserID)
		}
	}
	return out
}
