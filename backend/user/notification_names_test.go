package user

import (
	"encoding/json"
	"errors"
	"testing"

	"github.com/Jumpst3r/amberglow/backend/db"
)

func TestWithAccountName(t *testing.T) {
	calls := 0
	accounts := map[string]*db.UserRecord{
		"u_ada":   {UserID: "u_ada", DisplayName: "Ada Lovelace", Username: "ada"},
		"u_login": {UserID: "u_login", Username: "octocat"},
		"u_blank": {UserID: "u_blank", DisplayName: "  \u200e ", Username: ""},
		"u_rtl":   {UserID: "u_rtl", DisplayName: "Eve\u202e\u0007 Evil"},
	}
	namer := newAccountNamer(func(id string) (*db.UserRecord, error) {
		calls++
		if id == "u_broken" {
			return nil, errors.New("db down")
		}
		return accounts[id], nil
	})

	name := func(kind, detail string) string {
		var d map[string]any
		if err := json.Unmarshal(namer.withAccountName(kind, json.RawMessage(detail)), &d); err != nil {
			t.Fatalf("detail does not parse: %v", err)
		}
		s, _ := d["user_name"].(string)
		return s
	}

	if got := name(db.NotifySignupJoined, `{"user_id":"u_ada"}`); got != "Ada Lovelace" {
		t.Errorf("display name: got %q", got)
	}
	if got := name(db.NotifySignupWaiting, `{"user_id":"u_login"}`); got != "octocat" {
		t.Errorf("username fallback: got %q", got)
	}
	if got := name(db.NotifySignupOverdue, `{"user_id":"u_rtl","minutes":30}`); got != "Eve Evil" {
		t.Errorf("control characters kept: got %q", got)
	}
	for _, id := range []string{"u_blank", "u_gone", "u_broken"} {
		if got := name(db.NotifySignupJoined, `{"user_id":"`+id+`"}`); got != "" {
			t.Errorf("%s: want no name, got %q", id, got)
		}
	}
	// Other kinds and odd details pass through untouched.
	if got := string(namer.withAccountName(db.NotifyAccountApproved, json.RawMessage(`{"user_id":"u_ada"}`))); got != `{"user_id":"u_ada"}` {
		t.Errorf("other kind changed: %s", got)
	}
	if got := string(namer.withAccountName(db.NotifySignupJoined, json.RawMessage(`not json`))); got != "not json" {
		t.Errorf("bad detail changed: %s", got)
	}
	// One lookup per account per read.
	before := calls
	name(db.NotifySignupJoined, `{"user_id":"u_ada"}`)
	if calls != before {
		t.Errorf("looked u_ada up again")
	}
}

func TestAccountLabelBounded(t *testing.T) {
	long := ""
	for i := 0; i < 100; i++ {
		long += "x"
	}
	got := accountLabel(&db.UserRecord{DisplayName: long})
	if r := []rune(got); len(r) != maxAccountNameRunes+1 || r[len(r)-1] != '\u2026' {
		t.Errorf("long name not cut: %q", got)
	}
}
