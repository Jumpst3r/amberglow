package email

import (
	"encoding/json"
	"flag"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/Jumpst3r/amberglow/backend/db"
)

var updateGolden = flag.Bool("update", false, "rewrite the golden files in testdata")

func digestFixture() db.DigestDetail {
	return db.DigestDetail{
		Sections: []db.DigestSection{{
			Collection: "Thesis/3D Vision",
			Papers: []db.DigestPaper{
				{DOI: "10.1/a", Title: "Open-Vocabulary Scene Graphs", Authors: "Ada Lovelace; Alan Turing; Grace Hopper",
					Venue: "CVPR", Year: "2026", Why: "Extends OpenScene to relational queries.", Collection: "Thesis/3D Vision"},
				{DOI: "10.1/b", Title: "Points & <Pixels>", Authors: "Bo Li", Year: "2025", Why: "Cites 3 papers in this collection", Collection: "Thesis/3D Vision"},
			},
		}},
		Authors: []db.DigestPaper{{DOI: "10.1/c", Title: "A Followed Result", Authors: "Ada Lovelace; Bo Li", Why: "New work by Ada Lovelace", Unscoped: true}},
		Watches: []db.DigestPaper{{DOI: "10.1/d", Title: "Watched Work", Why: "Matches your watch “scene graphs”", Collection: "Thesis/3D Vision"}},
	}
}

func golden(t *testing.T, name, got string) {
	t.Helper()
	path := filepath.Join("testdata", name)
	if *updateGolden {
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("reading %s (run with -update to create it): %v", path, err)
	}
	if string(want) != got {
		t.Errorf("%s differs from the golden file (run with -update if the change is intended)\n--- got ---\n%s", name, got)
	}
}

// TestRenderDigest pins the digest email: subject, both parts against golden
// files, escaping, links into Discover and to the DOI, and the one-click
// unsubscribe headers.
func TestRenderDigest(t *testing.T) {
	withLegalPages(t)
	t.Setenv("JWT_SECRET", "golden-secret")
	digestEnabled = func(string) (bool, error) { return true, nil }
	defer func() { digestEnabled = db.DigestEnabled }()

	detail, _ := json.Marshal(digestFixture())
	e := db.OutboxEmail{ID: 1, UserID: "reader", To: "reader@example.com", Kind: db.NotifyDiscoveryDigest, Detail: detail}
	lookup := func(string) (*db.UserRecord, error) {
		return &db.UserRecord{UserID: "reader", DisplayName: "Rita"}, nil
	}
	msg, err := render(e, "https://app.example.com", lookup)
	if err != nil {
		t.Fatal(err)
	}
	if msg.Subject != "4 new papers for your collections" || msg.To != "reader@example.com" {
		t.Errorf("subject %q to %q", msg.Subject, msg.To)
	}
	golden(t, "digest.html", msg.HTML)
	golden(t, "digest.txt", msg.Text)

	if strings.Contains(msg.HTML, "<Pixels>") || !strings.Contains(msg.HTML, "Points &amp; &lt;Pixels&gt;") {
		t.Error("a title was not escaped")
	}
	if !strings.Contains(msg.HTML, "https://app.example.com/library/citations?collection=Thesis%2F3D%20Vision") ||
		!strings.Contains(msg.HTML, "https://doi.org/10.1/a") {
		t.Error("missing Discover or DOI links")
	}
	if !strings.Contains(msg.HTML, "https://app.example.com/terms") || !strings.Contains(msg.Text, "https://app.example.com/privacy") {
		t.Error("missing the legal links")
	}
	if strings.Contains(msg.HTML, "Extends OpenScene") || strings.Contains(msg.Text, "Extends OpenScene") {
		t.Error("the digest still shows the model's reason for a paper")
	}
	unsub := "https://app.example.com/api/email/unsubscribe?t=" + UnsubscribeToken("reader")
	if msg.Headers["List-Unsubscribe"] != "<"+unsub+">" || msg.Headers["List-Unsubscribe-Post"] != "List-Unsubscribe=One-Click" {
		t.Errorf("headers = %v", msg.Headers)
	}

	one := db.DigestDetail{Sections: []db.DigestSection{{Collection: "Robotics", Papers: []db.DigestPaper{{DOI: "10.1/x", Title: "X", Collection: "Robotics"}}}}}
	e.Detail, _ = json.Marshal(one)
	if msg, _ := render(e, "", lookup); msg.Subject != "1 new paper for Robotics" || msg.Headers != nil || strings.Contains(msg.Text, "Open in Discover") || strings.Contains(msg.Text, "Unsubscribe:") {
		t.Errorf("single paper without an app URL: %q %v", msg.Subject, msg.Headers)
	}
}

// TestDigestSkipsWhenNoLongerWanted pins the send-time check: a digest the
// reader unsubscribed from while it waited, or one with nothing in it, is
// dropped rather than sent.
func TestDigestSkipsWhenNoLongerWanted(t *testing.T) {
	lookup := func(string) (*db.UserRecord, error) { return &db.UserRecord{UserID: "reader"}, nil }
	detail, _ := json.Marshal(digestFixture())
	e := db.OutboxEmail{UserID: "reader", To: "r@example.com", Kind: db.NotifyDiscoveryDigest, Detail: detail}

	digestEnabled = func(string) (bool, error) { return false, nil }
	defer func() { digestEnabled = db.DigestEnabled }()
	if _, err := render(e, "", lookup); err != errSkip {
		t.Errorf("an unsubscribed digest rendered: %v", err)
	}
	digestEnabled = func(string) (bool, error) { return true, nil }
	e.Detail = []byte(`{"sections":[]}`)
	if _, err := render(e, "", lookup); err != errSkip {
		t.Errorf("an empty digest rendered: %v", err)
	}
}

// TestUnsubscribeToken pins the token: it names its account, any tampering
// is refused, and without a secret there is no token at all.
func TestUnsubscribeToken(t *testing.T) {
	t.Setenv("JWT_SECRET", "s1")
	tok := UnsubscribeToken("reader@example.com")
	if id, err := parseUnsubscribeToken(tok); err != nil || id != "reader@example.com" {
		t.Fatalf("round trip = %q, %v", id, err)
	}
	other := UnsubscribeToken("other@example.com")
	idPart, _, _ := strings.Cut(tok, ".")
	_, otherMAC, _ := strings.Cut(other, ".")
	for _, bad := range []string{"", "nodot", tok + "x", idPart + "." + otherMAC, strings.ToUpper(tok)} {
		if _, err := parseUnsubscribeToken(bad); err == nil {
			t.Errorf("accepted tampered token %q", bad)
		}
	}
	t.Setenv("JWT_SECRET", "s2")
	if _, err := parseUnsubscribeToken(tok); err == nil {
		t.Error("a token survived a secret rotation")
	}
	t.Setenv("JWT_SECRET", "")
	if UnsubscribeToken("reader") != "" || UnsubscribeURL("https://app", "reader") != "" {
		t.Error("made a token without a secret")
	}
}

// TestUnsubscribeEndpoints pins the endpoints: a GET only confirms, the POST
// (form or one-click) unsubscribes and is idempotent, and a bad token changes
// nothing.
func TestUnsubscribeEndpoints(t *testing.T) {
	t.Setenv("JWT_SECRET", "s1")
	var calls []string
	disableDigest = func(id string) (bool, error) {
		calls = append(calls, id)
		return len(calls) == 1, nil
	}
	defer func() { disableDigest = db.DisableDigest }()
	gin.SetMode(gin.TestMode)
	r := gin.New()
	RegisterPublicRoutes(r.Group("/api"))
	tok := UnsubscribeToken("reader")

	do := func(method, target string, form url.Values) *httptest.ResponseRecorder {
		var req *http.Request
		if form != nil {
			req = httptest.NewRequest(method, target, strings.NewReader(form.Encode()))
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		} else {
			req = httptest.NewRequest(method, target, nil)
		}
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		return w
	}

	if w := do(http.MethodGet, "/api/email/unsubscribe?t="+tok, nil); w.Code != 200 || !strings.Contains(w.Body.String(), "<form method=\"post\"") || len(calls) != 0 {
		t.Fatalf("GET = %d, calls %v", w.Code, calls)
	}
	// One-click: the token in the URL, the RFC 8058 body.
	if w := do(http.MethodPost, "/api/email/unsubscribe?t="+tok, url.Values{"List-Unsubscribe": {"One-Click"}}); w.Code != 200 || !strings.Contains(w.Body.String(), "unsubscribed") {
		t.Fatalf("one-click POST = %d", w.Code)
	}
	if w := do(http.MethodPost, "/api/email/unsubscribe", url.Values{"t": {tok}}); w.Code != 200 {
		t.Fatalf("form POST again = %d", w.Code)
	}
	if len(calls) != 2 || calls[0] != "reader" {
		t.Errorf("calls = %v", calls)
	}
	if w := do(http.MethodPost, "/api/email/unsubscribe?t=bogus.token", nil); w.Code != http.StatusBadRequest || len(calls) != 2 {
		t.Errorf("bad token = %d, calls %v", w.Code, calls)
	}
	if w := do(http.MethodGet, "/api/email/unsubscribe?t=bogus", nil); w.Code != http.StatusBadRequest {
		t.Errorf("bad token GET = %d", w.Code)
	}
}

// withLegalPages renders as a deployment with Terms and Privacy pages does
// (the hosted service); the core has none.
func withLegalPages(t *testing.T) {
	t.Helper()
	prev := LegalPages
	LegalPages = []LegalPage{{Label: "Terms of Use", Path: "/terms"}, {Label: "Privacy Policy", Path: "/privacy"}}
	t.Cleanup(func() { LegalPages = prev })
}
