package admin

import (
	"context"
	"errors"
	"testing"

	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/rag"
)

// The type stage reads again a PDF whose read failed at ingest, paper or
// not, records what came of it, and keeps a paper the indexes found a paper.
func TestTypeOneRetriesFailedReads(t *testing.T) {
	requireTestDB(t)
	const user = "type-backfill-user"
	ids := map[string]string{
		"failed non-paper":       "dddddddd-0000-0000-0000-000000000001",
		"failed paper, no index": "dddddddd-0000-0000-0000-000000000002",
		"failed paper in DBLP":   "dddddddd-0000-0000-0000-000000000003",
		"read paper":             "dddddddd-0000-0000-0000-000000000004",
		"classifier fails":       "dddddddd-0000-0000-0000-000000000005",
	}
	t.Cleanup(func() { _, _ = db.DB.Exec(`DELETE FROM documents WHERE user_id = $1`, user) })
	insert := func(id string, paper bool, inference, dblp string) {
		t.Helper()
		if _, err := db.DB.Exec(`
			INSERT INTO documents (id, file_name, description, user_id, user_name, is_research_paper, pdf_blob_name, work_inference, dblp_rec)
			VALUES ($1, 'x.pdf', 'X', $2, 'T', $3, $4, $5, $6)`, id, user, paper, "blob-"+id, inference, dblp); err != nil {
			t.Fatal(err)
		}
	}
	insert(ids["failed non-paper"], false, db.WorkInferenceFailed, "")
	insert(ids["failed paper, no index"], true, db.WorkInferenceFailed, "")
	insert(ids["failed paper in DBLP"], true, db.WorkInferenceFailed, "conf/x/Y20")
	insert(ids["read paper"], true, db.WorkInferenceOK, "")
	insert(ids["classifier fails"], false, db.WorkInferenceFailed, "")

	orig := classifyStoredPDF
	t.Cleanup(func() { classifyStoredPDF = orig })
	classifyStoredPDF = func(_ context.Context, blob string) (rag.InferredMetadata, error) {
		if blob == "blob-"+ids["classifier fails"] {
			return rag.InferredMetadata{}, errors.New("rate limited")
		}
		return rag.InferredMetadata{ItemType: "standard", Publisher: "IETF", Number: "RFC 9110", Date: "2022-06", ISBN: ""}, nil
	}

	docs, err := db.UntypedDocuments("dddddddd-0000-0000-0000-000000000000", 10)
	if err != nil {
		t.Fatal(err)
	}
	byID := map[string]db.Document{}
	for _, d := range docs {
		byID[d.ID] = d
	}
	classified := 0
	got := map[string]typeOutcome{}
	for name, id := range ids {
		d, ok := byID[id]
		if !ok {
			t.Fatalf("%s not listed as untyped", name)
		}
		got[name] = typeOne(d, "test-run", &classified)
	}

	want := map[string]typeOutcome{
		"failed non-paper":       typedClassified,
		"failed paper, no index": typedClassified,
		"failed paper in DBLP":   typeSkipped,
		"read paper":             typeSkipped,
		"classifier fails":       typeError,
	}
	for name, w := range want {
		if got[name] != w {
			t.Errorf("%s: outcome %v, want %v", name, got[name], w)
		}
	}

	read := func(id string) (itemType, inference, number string, paper bool) {
		t.Helper()
		if err := db.DB.QueryRow(`SELECT item_type, work_inference, COALESCE(number, ''), is_research_paper FROM documents WHERE id = $1`, id).
			Scan(&itemType, &inference, &number, &paper); err != nil {
			t.Fatal(err)
		}
		return
	}
	if typ, inf, num, paper := read(ids["failed non-paper"]); typ != "standard" || inf != db.WorkInferenceOK || num != "RFC 9110" || paper {
		t.Errorf("failed non-paper: %q %q %q %v", typ, inf, num, paper)
	}
	if typ, inf, _, paper := read(ids["failed paper, no index"]); typ != "standard" || inf != db.WorkInferenceOK || paper {
		t.Errorf("failed paper with no index record: %q %q %v", typ, inf, paper)
	}
	if typ, inf, _, paper := read(ids["failed paper in DBLP"]); typ != "" || inf != db.WorkInferenceUnknown || !paper {
		t.Errorf("failed paper found in DBLP: %q %q %v", typ, inf, paper)
	}
	if typ, inf, _, _ := read(ids["classifier fails"]); typ != "" || inf != db.WorkInferenceFailed {
		t.Errorf("a failed retry changed the row: %q %q", typ, inf)
	}
	if typ, _, _, _ := read(ids["read paper"]); typ != "" {
		t.Errorf("a paper read at ingest was retyped: %q", typ)
	}

	n, err := db.CountTypeCandidates()
	if err != nil {
		t.Fatal(err)
	}
	if n < 1 {
		t.Errorf("the still-failed row is not counted: %d", n)
	}
}
