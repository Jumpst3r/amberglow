package db

import (
	"crypto/rand"
	"encoding/base64"
	"testing"
	"time"
)

// randToken returns a unique URL-safe token so each subtest's share link has
// its own primary key.
func randToken(t *testing.T) string {
	t.Helper()
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		t.Fatalf("generating token: %v", err)
	}
	return base64.RawURLEncoding.EncodeToString(b)
}

// makeShareFixtureCollection creates a throwaway collection owned by owner and
// returns its id, registering cleanup so the row does not leak between tests.
func makeShareFixtureCollection(t *testing.T, owner, name string) string {
	t.Helper()
	var id string
	if err := DB.QueryRow(`
		INSERT INTO collections (owner_id, name) VALUES ($1, $2) RETURNING id`,
		owner, name).Scan(&id); err != nil {
		t.Fatalf("creating fixture collection: %v", err)
	}
	t.Cleanup(func() {
		_, _ = DB.Exec(`DELETE FROM collections WHERE id = $1`, id)
	})
	return id
}

func TestShareLinkExpiry(t *testing.T) {
	requireTestDB(t)

	owner := "share-expiry-owner"
	colID := makeShareFixtureCollection(t, owner, "Expiry Fixture")

	t.Run("nil expiry never expires", func(t *testing.T) {
		token := randToken(t)
		sl, err := CreateShareLink(colID, owner, "read", token, "", nil, nil)
		if err != nil {
			t.Fatalf("CreateShareLink: %v", err)
		}
		if sl.ExpiresAt != nil {
			t.Errorf("ExpiresAt = %v, want nil for a non-expiring link", sl.ExpiresAt)
		}
		if sl.IsExpired() {
			t.Error("a link with no expiry must never be expired")
		}
		if !sl.IsLive() {
			t.Error("a fresh non-expiring link should be live")
		}
		if got := LiveShareTokenCreator(token); got != owner {
			t.Errorf("LiveShareTokenCreator = %q, want %q", got, owner)
		}
	})

	t.Run("future expiry is live", func(t *testing.T) {
		token := randToken(t)
		future := time.Now().Add(24 * time.Hour)
		sl, err := CreateShareLink(colID, owner, "read", token, "", nil, &future)
		if err != nil {
			t.Fatalf("CreateShareLink: %v", err)
		}
		if sl.ExpiresAt == nil {
			t.Fatal("ExpiresAt should be set for an expiring link")
		}
		if sl.IsExpired() {
			t.Error("a link expiring in the future must not be expired")
		}
		if got := LiveShareTokenCreator(token); got != owner {
			t.Errorf("LiveShareTokenCreator = %q, want %q for a live link", got, owner)
		}
	})

	t.Run("past expiry is dead", func(t *testing.T) {
		token := randToken(t)
		past := time.Now().Add(-time.Minute)
		sl, err := CreateShareLink(colID, owner, "read", token, "", nil, &past)
		if err != nil {
			t.Fatalf("CreateShareLink: %v", err)
		}
		if !sl.IsExpired() {
			t.Error("a link with a past expiry must be expired")
		}
		if sl.IsLive() {
			t.Error("an expired link must not be live")
		}
		// An expired link closes the auto-approval path, so no creator leaks.
		if got := LiveShareTokenCreator(token); got != "" {
			t.Errorf("LiveShareTokenCreator = %q, want empty for an expired link", got)
		}

		// Round-trip through the token lookup keeps the expiry.
		fetched, err := GetShareLinkByToken(token)
		if err != nil {
			t.Fatalf("GetShareLinkByToken: %v", err)
		}
		if fetched == nil || !fetched.IsExpired() {
			t.Error("fetched link should report as expired")
		}
	})

	t.Run("revoked link is never a live creator", func(t *testing.T) {
		token := randToken(t)
		if _, err := CreateShareLink(colID, owner, "read", token, "", nil, nil); err != nil {
			t.Fatalf("CreateShareLink: %v", err)
		}
		if _, err := DB.Exec(`UPDATE collection_share_links SET revoked = TRUE WHERE token_hash = $1`, HashLinkToken(token)); err != nil {
			t.Fatalf("revoking link: %v", err)
		}
		if got := LiveShareTokenCreator(token); got != "" {
			t.Errorf("LiveShareTokenCreator = %q, want empty for a revoked link", got)
		}
	})
}

func TestCountCollectionMembers(t *testing.T) {
	requireTestDB(t)

	owner := "count-members-owner"
	shared := makeShareFixtureCollection(t, owner, "count-members-shared")
	alone := makeShareFixtureCollection(t, owner, "count-members-alone")
	for _, u := range []string{"count-members-a", "count-members-b"} {
		if _, err := DB.Exec(`INSERT INTO collection_members (collection_id, user_id, permission) VALUES ($1, $2, 'read')`, shared, u); err != nil {
			t.Fatalf("adding member %s: %v", u, err)
		}
	}
	t.Cleanup(func() { _, _ = DB.Exec(`DELETE FROM collection_members WHERE collection_id = $1`, shared) })

	counts, err := CountCollectionMembers([]string{shared, alone})
	if err != nil {
		t.Fatalf("CountCollectionMembers: %v", err)
	}
	if counts[shared] != 2 {
		t.Errorf("shared collection: got %d members, want 2", counts[shared])
	}
	if counts[alone] != 0 {
		t.Errorf("unshared collection: got %d members, want 0", counts[alone])
	}
	members, err := ListCollectionMembers(shared)
	if err != nil {
		t.Fatalf("ListCollectionMembers: %v", err)
	}
	if len(members) != counts[shared] {
		t.Errorf("count %d disagrees with ListCollectionMembers (%d)", counts[shared], len(members))
	}

	empty, err := CountCollectionMembers(nil)
	if err != nil || len(empty) != 0 {
		t.Errorf("no ids: got %v, %v; want empty map, nil", empty, err)
	}
}
