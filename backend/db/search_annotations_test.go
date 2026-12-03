package db

import (
	"strings"
	"testing"
)

func TestPrefixTSQuery(t *testing.T) {
	cases := map[string]string{
		"Ka":                  "ka:*",
		"kalman  filt":        "kalman:* & filt:*",
		`"x" & !y | z:* (w)`:  "x:* & y:* & z:* & w:*",
		"   ":                 "",
		"--":                  "",
		"Straße über":         "straße:* & über:*",
		"a b c d e f g h i j": "a:* & b:* & c:* & d:* & e:* & f:* & g:* & h:*",
	}
	for in, want := range cases {
		if got := prefixTSQuery(in); got != want {
			t.Errorf("prefixTSQuery(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestSearchAnnotations(t *testing.T) {
	requireTestDB(t)
	const userID = "annotation-search-test@example.com"
	cleanup := seedSearchFixture(t, userID)
	defer cleanup()

	const residual = "22222222-2222-2222-2222-222222222222"
	if _, err := DB.Exec(`
		INSERT INTO highlights (user_id, document_id, selected_text, note, page_number, color)
		VALUES ($1, $2, 'The Kalman filter is a recursive estimator.', '', 4, 'amber'),
		       ($1, $2, 'Shortcut connections skip one or more layers.', 'compare with Kaiming init', 2, 'green'),
		       ('someone-else@example.com', $2, 'Kalman filters everywhere', '', 1, 'amber')`,
		userID, residual); err != nil {
		t.Fatalf("seeding highlights: %v", err)
	}

	t.Run("matches word prefixes, one row per highlight", func(t *testing.T) {
		hits, err := SearchAnnotations(userID, "Ka", 20)
		if err != nil {
			t.Fatalf("SearchAnnotations: %v", err)
		}
		if len(hits) != 2 {
			t.Fatalf("got %d hits, want the caller's two highlights: %+v", len(hits), hits)
		}
		for _, h := range hits {
			if h.Kind != "highlight" || h.DocumentID != residual || h.DocumentTitle != "Deep Residual Learning for Image Recognition" {
				t.Errorf("unexpected hit %+v", h)
			}
			if h.Page == 0 {
				t.Errorf("highlight hit has no page: %+v", h)
			}
		}
	})

	t.Run("marks the match in the passage and in the comment", func(t *testing.T) {
		hits, err := SearchAnnotations(userID, "kaiming", 20)
		if err != nil {
			t.Fatalf("SearchAnnotations: %v", err)
		}
		if len(hits) != 1 {
			t.Fatalf("got %d hits, want 1: %+v", len(hits), hits)
		}
		if !strings.Contains(hits[0].Comment, "[[hl]]Kaiming[[/hl]]") {
			t.Errorf("comment = %q, want the match marked", hits[0].Comment)
		}
		if !strings.Contains(hits[0].Snippet, "Shortcut connections") {
			t.Errorf("snippet = %q, want the highlighted passage", hits[0].Snippet)
		}
	})

	t.Run("matches a note", func(t *testing.T) {
		hits, err := SearchAnnotations(userID, "vanish", 20)
		if err != nil {
			t.Fatalf("SearchAnnotations: %v", err)
		}
		if len(hits) != 1 || hits[0].Kind != "note" || hits[0].ID != residual {
			t.Fatalf("got %+v, want the residual paper's note", hits)
		}
		if !strings.Contains(hits[0].Snippet, "[[hl]]vanishing[[/hl]]") {
			t.Errorf("snippet = %q, want the match marked", hits[0].Snippet)
		}
	})

	t.Run("a query of punctuation finds nothing and does not fail", func(t *testing.T) {
		hits, err := SearchAnnotations(userID, "&&", 20)
		if err != nil {
			t.Fatalf("SearchAnnotations: %v", err)
		}
		if len(hits) != 0 {
			t.Errorf("got %d hits", len(hits))
		}
	})

	t.Run("is scoped to the caller", func(t *testing.T) {
		hits, err := SearchAnnotations("someone-else@example.com", "kalman", 20)
		if err != nil {
			t.Fatalf("SearchAnnotations: %v", err)
		}
		if len(hits) != 0 {
			t.Errorf("another reader's search saw %d annotations on documents they do not own", len(hits))
		}
	})
}

func TestAuthorIdentityCache(t *testing.T) {
	requireTestDB(t)
	const doi = "10.1234/Cache-Test"
	defer DB.Exec(`DELETE FROM author_identity_cache WHERE doi = lower($1)`, doi)

	if got, err := GetAuthorIdentity(doi, "kaiming he"); err != nil || got != nil {
		t.Fatalf("empty cache: got %+v, %v", got, err)
	}
	if err := PutAuthorIdentity(doi, "kaiming he", &AuthorIdentity{AuthorID: "A1", Name: "Kaiming He", ORCID: "0000-0001", Affiliation: "Meta"}); err != nil {
		t.Fatalf("PutAuthorIdentity: %v", err)
	}
	got, err := GetAuthorIdentity(strings.ToUpper(doi), "kaiming he")
	if err != nil || got == nil || got.AuthorID != "A1" || got.Affiliation != "Meta" {
		t.Fatalf("got %+v, %v", got, err)
	}
	// A miss is cached too, and overwrites.
	if err := PutAuthorIdentity(doi, "kaiming he", nil); err != nil {
		t.Fatalf("PutAuthorIdentity(nil): %v", err)
	}
	got, err = GetAuthorIdentity(doi, "kaiming he")
	if err != nil || got == nil || got.AuthorID != "" {
		t.Fatalf("cached miss: got %+v, %v", got, err)
	}
	// A stale answer is not served.
	DB.Exec(`UPDATE author_identity_cache SET resolved_at = NOW() - INTERVAL '60 days' WHERE doi = lower($1)`, doi)
	if got, err := GetAuthorIdentity(doi, "kaiming he"); err != nil || got != nil {
		t.Fatalf("stale entry: got %+v, %v", got, err)
	}
}
