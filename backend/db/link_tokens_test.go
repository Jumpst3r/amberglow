package db

import (
	"database/sql"
	"strings"
	"testing"
	"time"
)

const linkTestSecret = "link-token-test-secret-link-token-test"

// plaintextStored reports whether token appears anywhere in table's row
// text, the way a dump or a read of the table would show it.
func plaintextStored(t *testing.T, table, token string) bool {
	t.Helper()
	var n int
	if err := DB.QueryRow(`SELECT COUNT(*) FROM `+table+` x WHERE x::text LIKE '%' || $1 || '%'`, token).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n > 0
}

func TestSealedLinkTokenRoundTrip(t *testing.T) {
	t.Setenv("JWT_SECRET", linkTestSecret)
	sealed := sealLinkToken(linkPurposeInvite, "tok-abc")
	if !sealed.Valid || strings.Contains(sealed.String, "tok-abc") {
		t.Fatalf("sealed = %+v", sealed)
	}
	if got := openLinkToken(linkPurposeInvite, sealed, sql.NullString{}); got != "tok-abc" {
		t.Errorf("open = %q", got)
	}
	// Bound to its table.
	if got := openLinkToken(linkPurposeBibFeed, sealed, sql.NullString{}); got != "" {
		t.Errorf("opened under another purpose: %q", got)
	}
	// Under another JWT_SECRET it cannot be recovered (the link still
	// resolves by hash, but cannot be shown again).
	t.Setenv("JWT_SECRET", linkTestSecret+"-rotated")
	if got := openLinkToken(linkPurposeInvite, sealed, sql.NullString{}); got != "" {
		t.Errorf("opened under another secret: %q", got)
	}
	t.Setenv("JWT_SECRET", "")
	if s := sealLinkToken(linkPurposeInvite, "tok-abc"); s.Valid {
		t.Errorf("sealed without a key: %+v", s)
	}
}

// New links are stored without their plaintext, resolve by token, and are
// shown again only where the app needs it.
func TestLinkTokensAreNotStoredAsIssued(t *testing.T) {
	requireTestDB(t)
	t.Setenv("JWT_SECRET", linkTestSecret)
	owner := "link-tokens-owner@example.com"
	t.Cleanup(func() {
		DB.Exec(`DELETE FROM conversations WHERE user_email = $1`, owner)
		DB.Exec(`DELETE FROM collections WHERE owner_id = $1`, owner)
		DB.Exec(`DELETE FROM users WHERE user_id = $1`, owner)
	})
	if _, err := DB.Exec(`INSERT INTO users (user_id, username, status) VALUES ($1, 'L', 'approved') ON CONFLICT DO NOTHING`, owner); err != nil {
		t.Fatal(err)
	}
	var colID, convID string
	if err := DB.QueryRow(`INSERT INTO collections (owner_id, name) VALUES ($1, 'Links') RETURNING id`, owner).Scan(&colID); err != nil {
		t.Fatal(err)
	}
	if err := DB.QueryRow(`INSERT INTO conversations (id, user_email, query) VALUES (gen_random_uuid(), $1, 'q') RETURNING id`, owner).Scan(&convID); err != nil {
		t.Fatal(err)
	}

	colTok := "col-" + randToken(t)
	sl, err := CreateShareLink(colID, owner, "read", colTok, "", nil, nil)
	if err != nil || sl.Token != colTok {
		t.Fatalf("create share link: %+v %v", sl, err)
	}
	if got, _ := GetShareLinkByToken(colTok); got == nil || got.ID != sl.ID {
		t.Errorf("share link lookup: %+v", got)
	}
	if listed, _ := ListShareLinksByCollection(colID); len(listed) != 1 || listed[0].Token != "" {
		t.Errorf("listed collection links should carry no token: %+v", listed)
	}

	convTok := "conv-" + randToken(t)
	cl, err := CreateConversationShareLink(convID, owner, convTok, nil)
	if err != nil || cl.Token != convTok {
		t.Fatalf("create conversation link: %+v %v", cl, err)
	}
	if got, _ := GetConversationShareLinkByToken(convTok); got == nil || got.ID != cl.ID {
		t.Errorf("conversation link lookup: %+v", got)
	}
	if listed, _ := ListLiveConversationShareLinks(convID, owner); len(listed) != 1 || listed[0].Token != convTok {
		t.Errorf("conversation link not shown again: %+v", listed)
	}

	feedTok := "feed-" + randToken(t)
	if _, err := ReplaceBibFeed("6c1f0000-0000-4000-8000-0000000000f1", owner, FeedScope{}, feedTok); err != nil {
		t.Fatal(err)
	}
	if f, _ := LookupBibFeed(feedTok); f == nil {
		t.Error("feed lookup failed")
	}
	if f, _ := GetBibFeed(owner, FeedScope{}); f == nil || f.Token != feedTok {
		t.Errorf("feed not shown again: %+v", f)
	}

	inv, err := CreateInviteLink(NewInviteLink{Label: "link tokens test"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { DB.Exec(`DELETE FROM invite_links WHERE id = $1`, inv.ID) })
	if LiveInvite(inv.Token) == nil || !InviteTokenExists(inv.Token) {
		t.Error("invite lookup failed")
	}
	shown := false
	if all, _ := ListInviteLinks(); all != nil {
		for _, l := range all {
			if l.ID == inv.ID && l.Token == inv.Token {
				shown = true
			}
		}
	}
	if !shown {
		t.Error("invite not shown again to the admin")
	}

	for table, tok := range map[string]string{
		"collection_share_links":   colTok,
		"conversation_share_links": convTok,
		"bib_feeds":                feedTok,
		"invite_links":             inv.Token,
	} {
		if plaintextStored(t, table, tok) {
			t.Errorf("%s stores its token as issued", table)
		}
	}
	if LiveInvite("not-"+inv.Token) != nil || LiveShareTokenCreator("") != "" {
		t.Error("a wrong token resolved")
	}
}

// Rows from before hashing still resolve, and SealLegacyLinkTokens converts
// them: the plaintext goes, the link keeps working and is still shown where
// the app shows it.
func TestSealLegacyLinkTokens(t *testing.T) {
	requireTestDB(t)
	t.Setenv("JWT_SECRET", linkTestSecret)
	owner := "legacy-link-owner@example.com"
	t.Cleanup(func() {
		DB.Exec(`DELETE FROM conversations WHERE user_email = $1`, owner)
		DB.Exec(`DELETE FROM collections WHERE owner_id = $1`, owner)
	})
	var colID, convID string
	if err := DB.QueryRow(`INSERT INTO collections (owner_id, name) VALUES ($1, 'Legacy') RETURNING id`, owner).Scan(&colID); err != nil {
		t.Fatal(err)
	}
	if err := DB.QueryRow(`INSERT INTO conversations (id, user_email, query) VALUES (gen_random_uuid(), $1, 'q') RETURNING id`, owner).Scan(&convID); err != nil {
		t.Fatal(err)
	}
	colTok, convTok, invTok := "legacy-col-"+randToken(t), "legacy-conv-"+randToken(t), "legacy-inv-"+randToken(t)
	// As an older build wrote them: plaintext only.
	if _, err := DB.Exec(`INSERT INTO collection_share_links (collection_id, token, created_by) VALUES ($1, $2, $3)`, colID, colTok, owner); err != nil {
		t.Fatal(err)
	}
	if _, err := DB.Exec(`INSERT INTO conversation_share_links (conversation_id, token, created_by, expires_at) VALUES ($1, $2, $3, $4)`, convID, convTok, owner, time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	var invID int64
	if err := DB.QueryRow(`INSERT INTO invite_links (token, label) VALUES ($1, 'legacy') RETURNING id`, invTok).Scan(&invID); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { DB.Exec(`DELETE FROM invite_links WHERE id = $1`, invID) })

	check := func(stage string) {
		t.Helper()
		if sl, _ := GetShareLinkByToken(colTok); sl == nil {
			t.Errorf("%s: collection link does not resolve", stage)
		}
		if LiveShareTokenCreator(colTok) != owner {
			t.Errorf("%s: collection link creator not found", stage)
		}
		if cl, _ := GetConversationShareLinkByToken(convTok); cl == nil {
			t.Errorf("%s: conversation link does not resolve", stage)
		}
		if listed, _ := ListLiveConversationShareLinks(convID, owner); len(listed) != 1 || listed[0].Token != convTok {
			t.Errorf("%s: conversation link not shown: %+v", stage, listed)
		}
		if LiveInvite(invTok) == nil {
			t.Errorf("%s: invite does not resolve", stage)
		}
	}
	check("before conversion")

	if n, err := SealLegacyLinkTokens(); err != nil || n < 3 {
		t.Fatalf("SealLegacyLinkTokens = %d, %v; want at least the 3 legacy rows", n, err)
	}
	for table, tok := range map[string]string{
		"collection_share_links":   colTok,
		"conversation_share_links": convTok,
		"invite_links":             invTok,
	} {
		if plaintextStored(t, table, tok) {
			t.Errorf("%s still stores a legacy token as issued", table)
		}
	}
	check("after conversion")
	if n, err := SealLegacyLinkTokens(); err != nil || n != 0 {
		t.Errorf("second run = %d, %v; want nothing left to convert", n, err)
	}
}
