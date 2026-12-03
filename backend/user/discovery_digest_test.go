package user

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/middleware"
)

func seedDigestReader(t *testing.T, optIn bool) func() {
	t.Helper()
	if _, err := db.DB.Exec(`
		INSERT INTO users (user_id, username, status, last_seen_at, email, email_verified, notify_email_opt_in, discovery_digest)
		VALUES ($1, 'Feed', 'approved', NOW() - INTERVAL '20 days', 'feed@example.com', TRUE, $2, 'weekly')
		ON CONFLICT (user_id) DO UPDATE SET last_seen_at = EXCLUDED.last_seen_at, email = EXCLUDED.email,
			email_verified = TRUE, notify_email_opt_in = EXCLUDED.notify_email_opt_in, discovery_digest = 'weekly',
			digest_sent_at = NULL`, feedUser, optIn); err != nil {
		t.Fatal(err)
	}
	return func() {
		db.DB.Exec(`DELETE FROM email_outbox WHERE user_id = $1`, feedUser)
		db.DB.Exec(`DELETE FROM discovery_digest_items WHERE user_id = $1`, feedUser)
		db.DB.Exec(`DELETE FROM discovery_feedback WHERE user_id = $1`, feedUser)
		db.DB.Exec(`DELETE FROM users WHERE user_id = $1`, feedUser)
	}
}

func outboxCount(t *testing.T) int {
	t.Helper()
	var n int
	db.DB.QueryRow(`SELECT COUNT(*) FROM email_outbox WHERE user_id = $1 AND kind = $2`, feedUser, db.NotifyDiscoveryDigest).Scan(&n)
	return n
}

// TestDigestBuilder pins the digest: it names new papers per collection,
// never one paper twice, never a paper an earlier digest sent; it is queued
// through the outbox with its papers remembered; and a week with nothing new
// sends nothing.
func TestDigestBuilder(t *testing.T) {
	requireTestDB(t)
	defer seedFeedFixture(t)()
	defer seedDigestReader(t, true)()

	now := time.Now()
	d, err := buildDigest(feedUser, now.Add(-7*24*time.Hour), now)
	if err != nil {
		t.Fatal(err)
	}
	// Mainline gained two papers this week to Fringe's one, so it leads.
	if len(d.Sections) != 2 || d.Sections[0].Collection != "Mainline" || d.Sections[1].Collection != "Fringe" {
		t.Fatalf("sections = %+v", d.Sections)
	}
	seen := map[string]bool{}
	for _, p := range d.Papers() {
		if seen[p.DOI] {
			t.Errorf("%s named twice", p.DOI)
		}
		seen[p.DOI] = true
		if p.Why == "" || p.Title == "" {
			t.Errorf("paper without a reason or title: %+v", p)
		}
	}
	if n := len(d.Sections[0].Papers); n != digestPerCollection {
		t.Errorf("Mainline has %d papers, want %d", n, digestPerCollection)
	}

	// Nothing arrived since now: the same digest built later is empty.
	if later, _ := buildDigest(feedUser, now.Add(time.Minute), now); len(later.Papers()) != 0 {
		t.Errorf("nothing new, but got %+v", later.Papers())
	}

	cand := db.DigestCandidate{UserID: feedUser, Day: int(now.Weekday())}
	if !sendDigest(cand, now) || outboxCount(t) != 1 {
		t.Fatalf("the digest was not queued (outbox %d)", outboxCount(t))
	}
	s, _ := db.GetDigestSettings(feedUser)
	if s.SentAt == nil {
		t.Fatal("digest_sent_at not stamped")
	}
	if dois, _ := db.NotifiedDiscoveryDOIs(feedUser, now.Add(-time.Hour)); len(dois) != len(seen) {
		t.Errorf("the inbox memory holds %d of the %d digested papers", len(dois), len(seen))
	}

	// The next digest never repeats them.
	again, _ := buildDigest(feedUser, now.Add(-7*24*time.Hour), now)
	for _, p := range again.Papers() {
		if seen[p.DOI] {
			t.Errorf("%s was sent again", p.DOI)
		}
	}

	// A week where everything has been answered for sends nothing.
	for _, doi := range []string{"10.9/main-a", "10.9/main-b", "10.9/main-c", "10.9/main-d", "10.9/main-e", "10.9/both"} {
		db.SetDiscoveryFeedback(feedUser, "Mainline", doi, "", db.DiscoveryHidden)
	}
	db.SetDiscoveryFeedback(feedUser, "Fringe", "10.9/fringe", "", db.DiscoveryHidden)
	db.SetDiscoveryFeedback(feedUser, "Fringe", "10.9/both", "", db.DiscoveryHidden)
	db.DB.Exec(`DELETE FROM discovery_digest_items WHERE user_id = $1`, feedUser)
	if sendDigest(cand, now) || outboxCount(t) != 1 {
		t.Errorf("an empty digest was queued (outbox %d)", outboxCount(t))
	}
}

// TestDigestLeadsWithActiveCollections pins the digest's choice of
// collections: the ones the reader works in most come first, whatever their
// names or sizes, and the reader's own activity is what counts.
func TestDigestLeadsWithActiveCollections(t *testing.T) {
	requireTestDB(t)
	defer seedFeedFixture(t)()
	defer seedDigestReader(t, true)()
	defer db.DB.Exec(`DELETE FROM highlights WHERE user_id = $1`, feedUser)
	defer db.DB.Exec(`DELETE FROM discovery_visits WHERE user_id = $1`, feedUser)

	now := time.Now()
	// Fringe is smaller, but it is where the reader has been working.
	if _, err := db.RecordDiscoveryVisit(feedUser, "Fringe"); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 3; i++ {
		if _, err := db.DB.Exec(`INSERT INTO highlights (user_id, document_id, selected_text) VALUES ($1, $2, 'x')`, feedUser, docFringe); err != nil {
			t.Fatal(err)
		}
	}
	// Someone else's highlight on Mainline is not the reader's activity.
	db.DB.Exec(`INSERT INTO highlights (user_id, document_id, selected_text) VALUES ('someone-else', $1, 'x')`, docMain1)
	defer db.DB.Exec(`DELETE FROM highlights WHERE user_id = 'someone-else'`)

	scores, err := db.CollectionInteraction(feedUser, now.Add(-digestInteractionWindow))
	if err != nil {
		t.Fatal(err)
	}
	if scores["Fringe"] <= scores["Mainline"] {
		t.Fatalf("scores = %v; Fringe should outrank Mainline", scores)
	}
	d, err := buildDigest(feedUser, now.Add(-7*24*time.Hour), now)
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Sections) == 0 || d.Sections[0].Collection != "Fringe" {
		t.Fatalf("sections = %+v; want Fringe first", d.Sections)
	}
}

func TestRankDigestCollections(t *testing.T) {
	old, recent := time.Unix(1000, 0), time.Unix(2000, 0)
	cols := []db.DiscoveryCollection{
		{Name: "alpha", UpdatedAt: recent},
		{Name: "Beta", UpdatedAt: old},
		{Name: "gamma", UpdatedAt: old},
		{Name: "delta", UpdatedAt: old},
	}
	rankDigestCollections(cols, map[string]float64{"gamma": 9, "delta": 3})
	var got []string
	for _, c := range cols {
		got = append(got, c.Name)
	}
	// Activity first, then the latest addition, then the name.
	if want := "gamma delta alpha Beta"; strings.Join(got, " ") != want {
		t.Errorf("order = %v, want %s", got, want)
	}
}

// TestDigestCandidatesRespectOptIns pins who gets a digest: it needs both the
// digest setting and the notification opt-in, and the sweep serves a digest
// reader who has not opened the app for weeks.
func TestDigestCandidatesRespectOptIns(t *testing.T) {
	requireTestDB(t)
	defer seedDigestReader(t, false)()
	has := func() bool {
		cands, err := db.ListDigestCandidates(digestMinGap, 1000)
		if err != nil {
			t.Fatal(err)
		}
		for _, c := range cands {
			if c.UserID == feedUser {
				return true
			}
		}
		return false
	}
	if has() {
		t.Error("a reader without the email opt-in is a candidate")
	}
	db.DB.Exec(`UPDATE users SET notify_email_opt_in = TRUE WHERE user_id = $1`, feedUser)
	if !has() {
		t.Error("an opted-in reader is not a candidate")
	}
	if active, _ := db.IsDiscoveryActiveUser(feedUser); !active {
		t.Error("a digest reader away for 20 days is not served")
	}
	if err := db.SetDigestSettings(feedUser, db.DigestOff, 1, ""); err != nil {
		t.Fatal(err)
	}
	if has() {
		t.Error("a reader who turned the digest off is a candidate")
	}
	if active, _ := db.IsDiscoveryActiveUser(feedUser); active {
		t.Error("an absent reader without the digest is still served")
	}
	if on, _ := db.DigestEnabled(feedUser); on {
		t.Error("DigestEnabled after turning it off")
	}
}

// TestDigestDue pins the send time: the reader's weekday from 08:00 in their
// time zone, UTC when unknown, at most once a week.
func TestDigestDue(t *testing.T) {
	// Monday 2026-11-23 07:30 UTC is 08:30 in Berlin and 02:30 in New York.
	now := time.Date(2026, 11, 23, 7, 30, 0, 0, time.UTC)
	cases := []struct {
		tz   string
		day  int
		want bool
	}{
		{"Europe/Berlin", 1, true},
		{"America/New_York", 1, false},
		{"", 1, false},
		{"Not/AZone", 1, false},
		{"Europe/Berlin", 2, false},
	}
	for _, c := range cases {
		if got := digestDue(db.DigestCandidate{Day: c.day, Timezone: c.tz}, now); got != c.want {
			t.Errorf("tz %q day %d: due %v, want %v", c.tz, c.day, got, c.want)
		}
	}
	recent := now.Add(-2 * 24 * time.Hour)
	if digestDue(db.DigestCandidate{Day: 1, Timezone: "Europe/Berlin", SentAt: &recent}, now) {
		t.Error("due again two days after the last one")
	}
	if d := digestDelay("someone"); d < 0 || d >= time.Hour || d != digestDelay("someone") {
		t.Errorf("delay %v", d)
	}
	if !strings.HasPrefix(digestSince(nil, now).String(), "2026-11-16") {
		t.Errorf("first digest reaches back to %v", digestSince(nil, now))
	}
}

// TestDigestSettingsEndpoint pins the settings route: the digest needs email
// notifications on, the time zone must be a real one, and the answer is the
// stored settings.
func TestDigestSettingsEndpoint(t *testing.T) {
	requireTestDB(t)
	defer seedDigestReader(t, false)()
	db.SetDigestSettings(feedUser, db.DigestOff, 1, "")

	r := watchRouter(feedUser)
	r.GET("/api/user/discovery-digest", func(c *gin.Context) { c.Set("user", &middleware.UserClaims{Email: feedUser}); digestSettingsHandler(c) })
	r.PUT("/api/user/discovery-digest", func(c *gin.Context) {
		c.Set("user", &middleware.UserClaims{Email: feedUser})
		setDigestSettingsHandler(c)
	})

	if code, body := doJSON(t, r, http.MethodPut, "/api/user/discovery-digest", map[string]any{"mode": "weekly", "day": 3}); code != http.StatusUnprocessableEntity || body["code"] != "email_not_ready" {
		t.Errorf("without email notifications = %d %v", code, body)
	}
	db.DB.Exec(`UPDATE users SET notify_email_opt_in = TRUE WHERE user_id = $1`, feedUser)
	if code, _ := doJSON(t, r, http.MethodPut, "/api/user/discovery-digest", map[string]any{"mode": "weekly", "day": 3, "timezone": "Mars/Olympus"}); code != http.StatusBadRequest {
		t.Errorf("bad zone = %d", code)
	}
	if code, _ := doJSON(t, r, http.MethodPut, "/api/user/discovery-digest", map[string]any{"mode": "daily"}); code != http.StatusBadRequest {
		t.Errorf("bad mode = %d", code)
	}
	code, body := doJSON(t, r, http.MethodPut, "/api/user/discovery-digest", map[string]any{"mode": "weekly", "day": 3, "timezone": "Europe/Zurich"})
	if code != http.StatusOK || body["mode"] != "weekly" || body["day"].(float64) != 3 || body["timezone"] != "Europe/Zurich" || body["email_ready"] != true {
		t.Errorf("save = %d %v", code, body)
	}
	if code, body := doJSON(t, r, http.MethodGet, "/api/user/discovery-digest", nil); code != http.StatusOK || body["day"].(float64) != 3 {
		t.Errorf("read = %d %v", code, body)
	}
}
