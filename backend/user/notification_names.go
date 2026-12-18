package user

import (
	"encoding/json"
	"strings"
	"unicode"

	"github.com/Jumpst3r/amberglow/backend/db"
)

// Sign-up notices store the account's internal id only ({"user_id": ...}),
// which tells an admin nothing. The inbox names the person instead, looked up
// as it is read, so notices stored before this, and names changed since,
// read right too. Nothing stored is rewritten.

// namedSignupKinds are the direct notifications about another account.
var namedSignupKinds = map[string]bool{
	db.NotifySignupWaiting: true,
	db.NotifySignupJoined:  true,
	db.NotifySignupOverdue: true,
}

// maxAccountNameRunes bounds a name shown in the inbox.
const maxAccountNameRunes = 60

// accountLabel is how an account is named to an admin: its display name, else
// its username (the provider login), else "" for the inbox to fall back on.
// Anyone can sign up, so control and invisible formatting characters, which
// can reorder or hide text, are dropped and the length is bounded.
func accountLabel(u *db.UserRecord) string {
	if u == nil {
		return ""
	}
	for _, s := range []string{u.DisplayName, u.Username} {
		if out := inertLabel(s); out != "" {
			return out
		}
	}
	return ""
}

func inertLabel(s string) string {
	var b strings.Builder
	n := 0
	for _, r := range s {
		if unicode.Is(unicode.Cc, r) || unicode.Is(unicode.Cf, r) {
			continue
		}
		if n == maxAccountNameRunes {
			b.WriteRune('\u2026')
			break
		}
		b.WriteRune(r)
		n++
	}
	return strings.TrimSpace(b.String())
}

// accountNamer looks accounts up once per inbox read.
type accountNamer struct {
	lookup func(userID string) (*db.UserRecord, error)
	names  map[string]string
}

func newAccountNamer(lookup func(string) (*db.UserRecord, error)) *accountNamer {
	return &accountNamer{lookup: lookup, names: map[string]string{}}
}

func (a *accountNamer) name(userID string) string {
	if name, done := a.names[userID]; done {
		return name
	}
	name := ""
	if u, err := a.lookup(userID); err == nil {
		name = accountLabel(u)
	}
	a.names[userID] = name
	return name
}

// withAccountName adds "user_name" to a sign-up notice's detail, naming the
// account its "user_id" points at. Other kinds, notices whose account is gone
// or has no name, and details that do not parse are returned unchanged.
func (a *accountNamer) withAccountName(kind string, detail json.RawMessage) json.RawMessage {
	if !namedSignupKinds[kind] {
		return detail
	}
	var d map[string]any
	if err := json.Unmarshal(detail, &d); err != nil || d == nil {
		return detail
	}
	id, _ := d["user_id"].(string)
	if id == "" {
		return detail
	}
	name := a.name(id)
	if name == "" {
		return detail
	}
	d["user_name"] = name
	out, err := json.Marshal(d)
	if err != nil {
		return detail
	}
	return out
}
