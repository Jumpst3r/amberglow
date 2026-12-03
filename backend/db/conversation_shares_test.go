package db

import (
	"database/sql"
	"errors"
	"testing"
	"time"
)

func TestConversationShareLinkExpiry(t *testing.T) {
	requireTestDB(t)
	owner := "share-owner@example.com"
	var convID string
	if err := DB.QueryRow(`INSERT INTO conversations (id, user_email, query) VALUES (gen_random_uuid(), $1, 'q') RETURNING id`, owner).Scan(&convID); err != nil {
		t.Fatalf("insert conversation: %v", err)
	}
	t.Cleanup(func() { DB.Exec(`DELETE FROM conversations WHERE id = $1`, convID) })

	soon := time.Now().Add(24 * time.Hour)
	link, err := CreateConversationShareLink(convID, owner, "tok-expiry-"+convID, &soon)
	if err != nil {
		t.Fatalf("create: %v", err)
	}

	// Another account cannot change it.
	if _, err := SetConversationShareLinkExpiry(link.ID, "someone-else@example.com", nil); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("stranger update: got %v, want ErrNoRows", err)
	}

	// The owner makes it permanent.
	updated, err := SetConversationShareLinkExpiry(link.ID, owner, nil)
	if err != nil || updated.ExpiresAt != nil {
		t.Fatalf("make permanent: link %+v, err %v", updated, err)
	}
	got, _ := GetConversationShareLinkByToken(link.Token)
	if got == nil || !got.IsLive() || got.ExpiresAt != nil {
		t.Fatalf("permanent link not live: %+v", got)
	}

	// It is listed as live; an expired link next to it is not.
	past := time.Now().Add(-time.Hour)
	if _, err := CreateConversationShareLink(convID, owner, "tok-expired-"+convID, &past); err != nil {
		t.Fatalf("create expired: %v", err)
	}
	links, err := ListLiveConversationShareLinks(convID, owner)
	if err != nil || len(links) != 1 || links[0].ID != link.ID {
		t.Fatalf("live links: %+v, err %v", links, err)
	}
	if others, _ := ListLiveConversationShareLinks(convID, "someone-else@example.com"); len(others) != 0 {
		t.Fatalf("stranger sees links: %+v", others)
	}

	// Revoked stays revoked: it cannot be revived by changing its expiry.
	if err := RevokeConversationShareLink(link.ID, owner); err != nil {
		t.Fatalf("revoke: %v", err)
	}
	if _, err := SetConversationShareLinkExpiry(link.ID, owner, nil); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("update revoked: got %v, want ErrNoRows", err)
	}
	if links, _ := ListLiveConversationShareLinks(convID, owner); len(links) != 0 {
		t.Fatalf("revoked link still listed: %+v", links)
	}
}
