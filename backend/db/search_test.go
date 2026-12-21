package db

import (
	"os"
	"slices"
	"strings"
	"testing"
)

// requireTestDB connects the package to a scratch database and skips when one
// is not configured, so `go test ./...` stays runnable without infrastructure.
// CI sets TEST_POSTGRES_URL against a service container.
func requireTestDB(t *testing.T) {
	t.Helper()
	dsn := os.Getenv("TEST_POSTGRES_URL")
	if dsn == "" {
		t.Skip("TEST_POSTGRES_URL not set; skipping database integration test")
	}
	if DB == nil {
		if err := Connect(dsn); err != nil {
			t.Fatalf("connecting to the test database: %v", err)
		}
	}
}

// seedSearchFixture inserts one user's small library and returns a cleanup.
func seedSearchFixture(t *testing.T, userID string) func() {
	t.Helper()

	docs := []struct {
		id, title, authors, venue, abstract, year string
	}{
		{"11111111-1111-1111-1111-111111111111",
			"Attention Is All You Need", "Ashish Vaswani", "NeurIPS",
			"We propose the Transformer, a model architecture based solely on attention mechanisms.", "2017"},
		{"22222222-2222-2222-2222-222222222222",
			"Deep Residual Learning for Image Recognition", "Kaiming He", "CVPR",
			"We present a residual learning framework to ease the training of deep networks.", "2016"},
		{"33333333-3333-3333-3333-333333333333",
			"A Note About Sharding", "Ann Lee", "SOSP",
			"Partitioning strategies for distributed key-value stores.", "2020"},
	}
	for _, d := range docs {
		if _, err := DB.Exec(`
			INSERT INTO documents (id, file_name, description, authors, venue, abstract, pub_year, user_id, user_name)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, 'Test User')`,
			d.id, d.title+".pdf", d.title, d.authors, d.venue, d.abstract, d.year, userID); err != nil {
			t.Fatalf("seeding %q: %v", d.title, err)
		}
	}

	// A note on the residual-learning paper, whose text appears in no document
	// metadata.
	if _, err := DB.Exec(`
		INSERT INTO document_notes (document_id, markdown, updated_by)
		VALUES ($1, $2, $3)`,
		docs[1].id, "Follow up on the vanishing gradient discussion in section 3.", userID); err != nil {
		t.Fatalf("seeding note: %v", err)
	}

	// A tag whose name appears nowhere else.
	var tagID string
	if err := DB.QueryRow(`INSERT INTO tags (user_id, name) VALUES ($1, 'thesis-chapter-4') RETURNING id`,
		userID).Scan(&tagID); err != nil {
		t.Fatalf("seeding tag: %v", err)
	}
	if _, err := DB.Exec(`INSERT INTO document_tags (document_id, tag_id) VALUES ($1, $2)`,
		docs[2].id, tagID); err != nil {
		t.Fatalf("linking tag: %v", err)
	}

	return func() {
		DB.Exec(`DELETE FROM documents WHERE user_id = $1`, userID)
		DB.Exec(`DELETE FROM tags WHERE user_id = $1`, userID)
	}
}

func TestSearchLibrary(t *testing.T) {
	requireTestDB(t)
	const userID = "search-test@example.com"
	cleanup := seedSearchFixture(t, userID)
	defer cleanup()

	ids := func(hits []SearchHit) map[string]SearchHit {
		m := map[string]SearchHit{}
		for _, h := range hits {
			m[h.Description] = h
		}
		return m
	}

	t.Run("matches a title", func(t *testing.T) {
		hits, err := SearchLibrary(userID, "attention", 50)
		if err != nil {
			t.Fatalf("SearchLibrary: %v", err)
		}
		if _, ok := ids(hits)["Attention Is All You Need"]; !ok {
			t.Errorf("expected the Transformer paper, got %d hits: %+v", len(hits), hits)
		}
	})

	t.Run("matches an abstract", func(t *testing.T) {
		// "Transformer" appears only in the abstract, never in a title.
		hits, err := SearchLibrary(userID, "transformer", 50)
		if err != nil {
			t.Fatalf("SearchLibrary: %v", err)
		}
		h, ok := ids(hits)["Attention Is All You Need"]
		if !ok {
			t.Fatalf("abstract text was not searchable; got %+v", hits)
		}
		if !slices.Contains(h.MatchedIn, "abstract") {
			t.Errorf("MatchedIn = %v, want it to include \"abstract\"", h.MatchedIn)
		}
		if !strings.Contains(h.AbstractSnippet, "[[hl]]Transformer[[/hl]]") {
			t.Errorf("AbstractSnippet = %q, want the matched word marked", h.AbstractSnippet)
		}
		if h.Snippet != "" {
			t.Errorf("Snippet = %q, want the abstract kept out of the notes' snippet", h.Snippet)
		}
	})

	t.Run("matches an abstract word still being typed", func(t *testing.T) {
		hits, err := SearchLibrary(userID, "partitio", 50)
		if err != nil {
			t.Fatalf("SearchLibrary: %v", err)
		}
		h, ok := ids(hits)["A Note About Sharding"]
		if !ok {
			t.Fatalf("a prefix of an abstract word found nothing; got %+v", hits)
		}
		if !strings.Contains(h.AbstractSnippet, "[[hl]]Partitioning[[/hl]]") {
			t.Errorf("AbstractSnippet = %q, want the prefix-matched word marked", h.AbstractSnippet)
		}
	})

	t.Run("a title match carries no abstract excerpt", func(t *testing.T) {
		hits, err := SearchLibrary(userID, "sharding", 50)
		if err != nil {
			t.Fatalf("SearchLibrary: %v", err)
		}
		h, ok := ids(hits)["A Note About Sharding"]
		if !ok {
			t.Fatalf("title match missing; got %+v", hits)
		}
		if h.AbstractSnippet != "" {
			t.Errorf("AbstractSnippet = %q, want none: the abstract does not say sharding", h.AbstractSnippet)
		}
	})

	t.Run("matches a note", func(t *testing.T) {
		// "vanishing gradient" appears only in the note.
		hits, err := SearchLibrary(userID, "vanishing gradient", 50)
		if err != nil {
			t.Fatalf("SearchLibrary: %v", err)
		}
		h, ok := ids(hits)["Deep Residual Learning for Image Recognition"]
		if !ok {
			t.Fatalf("note text was not searchable; got %+v", hits)
		}
		var sawNotes bool
		for _, s := range h.MatchedIn {
			if s == "notes" {
				sawNotes = true
			}
		}
		if !sawNotes {
			t.Errorf("MatchedIn = %v, want it to include \"notes\"", h.MatchedIn)
		}
		if h.Snippet == "" {
			t.Error("expected a snippet for a note match")
		}
	})

	t.Run("matches a tag name", func(t *testing.T) {
		hits, err := SearchLibrary(userID, "thesis-chapter-4", 50)
		if err != nil {
			t.Fatalf("SearchLibrary: %v", err)
		}
		if _, ok := ids(hits)["A Note About Sharding"]; !ok {
			t.Fatalf("tag name was not searchable; got %+v", hits)
		}
	})

	t.Run("supports quoted phrases", func(t *testing.T) {
		hits, err := SearchLibrary(userID, `"residual learning"`, 50)
		if err != nil {
			t.Fatalf("SearchLibrary: %v", err)
		}
		if len(hits) == 0 {
			t.Error("expected the phrase query to match the residual-learning paper")
		}
	})

	t.Run("is scoped to the caller", func(t *testing.T) {
		hits, err := SearchLibrary("someone-else@example.com", "attention", 50)
		if err != nil {
			t.Fatalf("SearchLibrary: %v", err)
		}
		if len(hits) != 0 {
			t.Errorf("search leaked %d documents to another user: %+v", len(hits), hits)
		}
	})

	t.Run("empty query returns nothing rather than everything", func(t *testing.T) {
		hits, err := SearchLibrary(userID, "   ", 50)
		if err != nil {
			t.Fatalf("SearchLibrary: %v", err)
		}
		if len(hits) != 0 {
			t.Errorf("empty query returned %d hits", len(hits))
		}
	})

	t.Run("respects the limit", func(t *testing.T) {
		hits, err := SearchLibrary(userID, "learning OR attention OR sharding", 1)
		if err != nil {
			t.Fatalf("SearchLibrary: %v", err)
		}
		if len(hits) > 1 {
			t.Errorf("limit 1 returned %d hits", len(hits))
		}
	})
}

func TestSearchLibraryMetadata(t *testing.T) {
	requireTestDB(t)
	const userID = "search-metadata-test@example.com"
	cleanup := seedSearchFixture(t, userID)
	defer cleanup()

	t.Run("matches a title, with no snippet", func(t *testing.T) {
		hits, err := SearchLibraryMetadata(userID, "attention", 50)
		if err != nil {
			t.Fatalf("SearchLibraryMetadata: %v", err)
		}
		if len(hits) != 1 || hits[0].Description != "Attention Is All You Need" {
			t.Fatalf("hits = %+v", hits)
		}
		if hits[0].Snippet != "" || len(hits[0].MatchedIn) != 1 || hits[0].MatchedIn[0] != "metadata" {
			t.Errorf("hit = %+v", hits[0])
		}
	})

	t.Run("never reaches notes or tags", func(t *testing.T) {
		for _, q := range []string{"vanishing gradient", "thesis-chapter-4"} {
			hits, err := SearchLibraryMetadata(userID, q, 50)
			if err != nil {
				t.Fatalf("SearchLibraryMetadata(%q): %v", q, err)
			}
			if len(hits) != 0 {
				t.Errorf("%q found %d hits through private text", q, len(hits))
			}
		}
	})

	t.Run("fills the page from metadata matches", func(t *testing.T) {
		hits, err := SearchLibraryMetadata(userID, "learning OR attention OR sharding", 2)
		if err != nil {
			t.Fatalf("SearchLibraryMetadata: %v", err)
		}
		if len(hits) != 2 {
			t.Errorf("limit 2 returned %d hits", len(hits))
		}
	})
}
