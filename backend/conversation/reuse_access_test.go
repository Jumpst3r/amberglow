package conversation

import (
	"context"
	"os"
	"sort"
	"strings"
	"testing"

	"github.com/Jumpst3r/amberglow/backend/db"
)

func requireReuseTestDB(t *testing.T) {
	t.Helper()
	dsn := os.Getenv("TEST_POSTGRES_URL")
	if dsn == "" {
		t.Skip("TEST_POSTGRES_URL not set; skipping database integration test")
	}
	if db.DB == nil {
		if err := db.Connect(dsn); err != nil {
			t.Fatalf("connecting to the test database: %v", err)
		}
	}
}

const (
	reuseOwner  = "reuse-acl-owner@example.com"
	reuseReader = "reuse-acl-reader@example.com"
	reuseDocA   = "2e05e000-0000-4000-8000-00000000000a"
	reuseDocB   = "2e05e000-0000-4000-8000-00000000000b"
	reuseDocC   = "2e05e000-0000-4000-8000-00000000000c"
)

// seedReuseFixture gives reuseOwner three papers: A in collection "A" and B
// in collection "B", both shared read-only with reuseReader, and C in no
// shared collection. It returns the two collections' ids.
func seedReuseFixture(t *testing.T) (colA, colB string) {
	t.Helper()
	cleanup := func() {
		db.DB.Exec(`DELETE FROM documents WHERE user_id = $1`, reuseOwner)
		db.DB.Exec(`DELETE FROM collections WHERE owner_id = $1`, reuseOwner)
	}
	cleanup()
	t.Cleanup(cleanup)
	for name, dst := range map[string]*string{"A": &colA, "B": &colB} {
		if err := db.DB.QueryRow(`INSERT INTO collections (owner_id, name) VALUES ($1, $2) RETURNING id`, reuseOwner, name).Scan(dst); err != nil {
			t.Fatal(err)
		}
		if _, err := db.DB.Exec(`INSERT INTO collection_members (collection_id, user_id, permission) VALUES ($1, $2, 'read')`, *dst, reuseReader); err != nil {
			t.Fatal(err)
		}
	}
	for id, col := range map[string]string{reuseDocA: colA, reuseDocB: colB, reuseDocC: ""} {
		var colArg any
		if col != "" {
			colArg = col
		}
		if _, err := db.DB.Exec(`INSERT INTO documents (id, file_name, user_id, user_name, collection_id) VALUES ($1, 'r.pdf', $2, 'O', $3)`, id, reuseOwner, colArg); err != nil {
			t.Fatal(err)
		}
		if col != "" {
			if _, err := db.DB.Exec(`INSERT INTO document_collections (document_id, collection_id) VALUES ($1, $2)`, id, col); err != nil {
				t.Fatal(err)
			}
		}
	}
	return colA, colB
}

func reusePrev() []Source {
	return []Source{
		{DocID: reuseDocA, Text: "a", ChunkIndex: 1},
		{DocID: reuseDocB, Text: "b", ChunkIndex: 1},
		{DocID: reuseDocC, Text: "c", ChunkIndex: 1},
		extSource("10.1/x", "Outside"),
	}
}

func reusedIDs(sources []Source) string {
	var ids []string
	for _, s := range sources {
		switch s.DocID {
		case reuseDocA:
			ids = append(ids, "A")
		case reuseDocB:
			ids = append(ids, "B")
		case reuseDocC:
			ids = append(ids, "C")
		default:
			ids = append(ids, "ext")
		}
	}
	sort.Strings(ids)
	return strings.Join(ids, ",")
}

// A reformat follow-up reuses only passages the reader could retrieve now:
// from papers they can still read, inside the current scope.
func TestReusedSourcesFollowAccessAndScope(t *testing.T) {
	requireReuseTestDB(t)
	colA, colB := seedReuseFixture(t)
	ctx := context.Background()

	cases := []struct {
		name, reader string
		scope        CollectionScope
		want         string
	}{
		{"owner, whole library", reuseOwner, CollectionScope{}, "A,B,C,ext"},
		{"collaborator: not the unshared paper", reuseReader, CollectionScope{}, "A,B,ext"},
		{"narrowed to one collection", reuseReader, CollectionScope{IDs: []string{colB}}, "B,ext"},
		{"narrowed to picked papers", reuseOwner, CollectionScope{DocIDs: []string{reuseDocC}}, "C,ext"},
		{"no reader", "", CollectionScope{}, "ext"},
	}
	for _, tc := range cases {
		if got := reusedIDs(reusedSources(ctx, tc.reader, reuseOwner, tc.scope, reusePrev())); got != tc.want {
			t.Errorf("%s: reused %q, want %q", tc.name, got, tc.want)
		}
	}

	// Removed from collection A since the last turn.
	if _, err := db.DB.Exec(`DELETE FROM collection_members WHERE collection_id = $1 AND user_id = $2`, colA, reuseReader); err != nil {
		t.Fatal(err)
	}
	if got := reusedIDs(reusedSources(ctx, reuseReader, reuseOwner, CollectionScope{IDs: []string{colB}}, reusePrev())); got != "B,ext" {
		t.Errorf("after leaving A: reused %q", got)
	}
	if got := reusedIDs(reusedSources(ctx, reuseReader, reuseOwner, CollectionScope{}, reusePrev())); got != "B,ext" {
		t.Errorf("after leaving A, unscoped: reused %q", got)
	}

	// The whole pipeline step: retrieveMultiDoc reads the reader from the
	// history, and the sources it hands to answer generation (and so to
	// neighbour expansion) are the filtered ones.
	hist := answerHistory{Turns: []priorTurn{{Query: "q", Sources: reusePrev()}}, Reader: reuseReader}
	r, err := retrieveMultiDoc(ctx, queryPlan{followUp: followUpReformat}, hist, reuseOwner, CollectionScope{IDs: []string{colB}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !r.reused || reusedIDs(r.sources) != "B,ext" {
		t.Errorf("retrieveMultiDoc reuse: reused=%v sources=%q", r.reused, reusedIDs(r.sources))
	}

	// Trashed since: gone for the owner too.
	if _, err := db.DB.Exec(`UPDATE documents SET deleted_at = NOW() WHERE id = $1`, reuseDocC); err != nil {
		t.Fatal(err)
	}
	if got := reusedIDs(reusedSources(ctx, reuseOwner, reuseOwner, CollectionScope{}, reusePrev())); got != "A,B,ext" {
		t.Errorf("after trashing C: reused %q", got)
	}
}

// A chat with one paper reuses only that paper's passages, and only while
// the reader can still read it.
func TestReusedSingleDocSourcesFollowAccess(t *testing.T) {
	requireReuseTestDB(t)
	colA, _ := seedReuseFixture(t)
	plan := queryPlan{followUp: followUpReformat}
	hist := answerHistory{Turns: []priorTurn{{Query: "q", Sources: reusePrev()}}, Reader: reuseReader}
	if got := reusedIDs(reusedSingleDocSources(context.Background(), plan, hist, reuseOwner, reuseDocA)); got != "A" {
		t.Fatalf("reused %q, want A", got)
	}
	if _, err := db.DB.Exec(`DELETE FROM collection_members WHERE collection_id = $1`, colA); err != nil {
		t.Fatal(err)
	}
	if got := reusedSingleDocSources(context.Background(), plan, hist, reuseOwner, reuseDocA); len(got) != 0 {
		t.Errorf("reused %q after access was removed", reusedIDs(got))
	}
}
