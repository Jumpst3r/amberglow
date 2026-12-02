package user

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/middleware"
	"github.com/Jumpst3r/amberglow/backend/zotero"
)

// The export's filename is interpolated into a Content-Disposition header, so
// an address carrying a quote or a path separator must not be able to break out
// of it.
func TestExportFilenameIsSafeForAHeader(t *testing.T) {
	cases := []struct {
		email string
		want  string
	}{
		{"reader@example.com", "reader_example.com"},
		{`we"ird@example.com`, "we_ird_example.com"},
		{"a/b@example.com", "a_b_example.com"},
		{"plain", "plain"},
	}
	for _, tc := range cases {
		got := exportFilenameSafe.ReplaceAllString(tc.email, "_")
		if got != tc.want {
			t.Errorf("sanitizing %q: got %q, want %q", tc.email, got, tc.want)
		}
	}
}

// TestAccountArchiveHoldsTheWholeAccount builds the export of a small but
// complete account against a real database: a conversation with a follow-up
// (whose UUID parent once made every export fail), nested collections, tags,
// notes, highlights and a stored PDF. The archive must be a valid zip whose
// RDF the Zotero import can read back, with the PDF where the RDF says.
func TestAccountArchiveHoldsTheWholeAccount(t *testing.T) {
	requireTestDB(t)
	const (
		owner   = "export-archive@example.com"
		withPDF = "1c0e0002-0002-4000-8000-0000000000e1"
		noPDF   = "1c0e0002-0002-4000-8000-0000000000e2"
		theirs  = "1c0e0002-0002-4000-8000-0000000000e3"
	)
	cleanup := func() {
		db.DB.Exec(`DELETE FROM conversations WHERE user_email = $1`, owner)
		db.DB.Exec(`DELETE FROM documents WHERE user_id = $1 OR id = $2`, owner, theirs)
		db.DB.Exec(`DELETE FROM collections WHERE owner_id = $1`, owner)
		db.DB.Exec(`DELETE FROM tags WHERE user_id = $1`, owner)
	}
	cleanup()
	t.Cleanup(cleanup)

	mustExec := func(q string, args ...any) {
		t.Helper()
		if _, err := db.DB.Exec(q, args...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	mustExec(`INSERT INTO documents (id, file_name, description, authors, user_id, user_name, venue, pub_year, doi, abstract, citation_key, pdf_blob_name)
		VALUES ($1, 'Lovelace: Notes?.pdf', 'Notes on the Engine', 'Ada Lovelace', $2, 'O', 'Memoirs', '1843', '10.1000/ae', 'An abstract.', 'lovelace1843', 'blob-e1.pdf')`, withPDF, owner)
	mustExec(`INSERT INTO documents (id, file_name, description, user_id, user_name) VALUES ($1, 'ref.bib', 'A reference', $2, 'O')`, noPDF, owner)
	colID, err := db.EnsureCollectionPath(owner, "Thesis/Related")
	if err != nil {
		t.Fatal(err)
	}
	if err := db.SetDocumentCollections(withPDF, []string{colID}, colID); err != nil {
		t.Fatal(err)
	}
	// A collaborator's upload into the owner's collection: listed, but its
	// PDF is not the owner's to export.
	mustExec(`INSERT INTO documents (id, file_name, description, user_id, user_name, pdf_blob_name) VALUES ($1, 'c.pdf', 'Collaborator paper', 'collaborator@example.com', 'C', 'blob-e3.pdf')`, theirs)
	if err := db.SetDocumentCollections(theirs, []string{colID}, colID); err != nil {
		t.Fatal(err)
	}
	tag, err := db.GetOrCreateTag(owner, "to-read", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := db.SetDocumentTags(withPDF, []string{tag.ID}); err != nil {
		t.Fatal(err)
	}
	if err := db.UpsertDocumentNotes(withPDF, owner, []byte{}, "<p>my note</p>"); err != nil {
		t.Fatal(err)
	}
	if err := db.CreateHighlight(&db.Highlight{UserID: owner, DocumentID: withPDF, SelectedText: "the engine weaves", Color: "teal", Note: "key idea", PageNumber: 3}); err != nil {
		t.Fatal(err)
	}
	var parent string
	if err := db.DB.QueryRow(`INSERT INTO conversations (id, user_email, query, answer) VALUES (gen_random_uuid(), $1, 'q1', 'a1') RETURNING id`, owner).Scan(&parent); err != nil {
		t.Fatal(err)
	}
	mustExec(`INSERT INTO conversations (id, user_email, query, parent_conversation_id) VALUES (gen_random_uuid(), $1, 'q2', $2)`, owner, parent)

	pdfBytes := []byte("%PDF-1.4 fake")
	prev := openExportPDF
	openExportPDF = func(_ context.Context, name string) (io.ReadCloser, error) {
		if name != "blob-e1.pdf" && name != "blob-e3.pdf" {
			return nil, errors.New("no such blob")
		}
		return io.NopCloser(bytes.NewReader(pdfBytes)), nil
	}
	t.Cleanup(func() { openExportPDF = prev })

	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.GET("/export", func(c *gin.Context) {
		c.Set("user", &middleware.UserClaims{Email: owner, Name: "O"})
		exportAccountHandler(c)
	})

	// The JSON-only export.
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/export?format=json", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("json export: %d %s", w.Code, w.Body)
	}
	var plain accountExport
	if err := json.Unmarshal(w.Body.Bytes(), &plain); err != nil {
		t.Fatal(err)
	}
	if len(plain.Conversations) != 2 || plain.Conversations[1].ParentConversationID != parent {
		t.Errorf("conversations: %+v", plain.Conversations)
	}

	// The archive.
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/export", nil))
	if w.Code != http.StatusOK || w.Header().Get("Content-Type") != "application/zip" {
		t.Fatalf("archive: %d %s", w.Code, w.Header().Get("Content-Type"))
	}
	zr, err := zip.NewReader(bytes.NewReader(w.Body.Bytes()), int64(w.Body.Len()))
	if err != nil {
		t.Fatalf("not a zip: %v", err)
	}
	read := func(name string) []byte {
		t.Helper()
		f, err := zr.Open(name)
		if err != nil {
			t.Fatalf("%s missing from the archive: %v", name, err)
		}
		defer f.Close()
		b, _ := io.ReadAll(f)
		return b
	}

	var sidecar accountExport
	if err := json.Unmarshal(read("amberglow.json"), &sidecar); err != nil {
		t.Fatal(err)
	}
	pdfPath := sidecar.Files[withPDF]
	if pdfPath != "files/"+withPDF+"/Lovelace_ Notes_.pdf" {
		t.Errorf("pdf path = %q", pdfPath)
	}
	if got := read(pdfPath); !bytes.Equal(got, pdfBytes) {
		t.Errorf("pdf bytes = %q", got)
	}
	if _, ok := sidecar.Files[theirs]; ok || len(sidecar.Files) != 1 {
		t.Errorf("only the owner's own PDF belongs in the archive: %v", sidecar.Files)
	}
	if sidecar.Version != 2 || len(sidecar.Documents) != 3 || len(sidecar.Highlights) != 1 || len(sidecar.Notes) != 1 ||
		len(sidecar.Conversations) != 2 || len(sidecar.Collections) != 2 {
		t.Errorf("sidecar counts: v%d docs %d hl %d notes %d convs %d cols %d", sidecar.Version, len(sidecar.Documents),
			len(sidecar.Highlights), len(sidecar.Notes), len(sidecar.Conversations), len(sidecar.Collections))
	}

	items, err := zotero.Parse(bytes.NewReader(read("amberglow-library.rdf")))
	if err != nil {
		t.Fatal(err)
	}
	var paper *zotero.Item
	for i := range items {
		if items[i].ID == "#item_"+withPDF {
			paper = &items[i]
		}
	}
	if len(items) != 3 || paper == nil {
		t.Fatalf("rdf items: %+v", items)
	}
	if paper.Title != "Notes on the Engine" || paper.DOI != "10.1000/ae" || paper.Abstract != "An abstract." ||
		paper.CitationKey != "lovelace1843" || paper.Authors != "Ada Lovelace" || paper.Year != "1843" {
		t.Errorf("rdf paper: %+v", paper)
	}
	if len(paper.AttachmentPaths) != 1 || paper.AttachmentPaths[0] != pdfPath {
		t.Errorf("attachment = %v, want %s", paper.AttachmentPaths, pdfPath)
	}
	if len(paper.Collections) != 1 || paper.Collections[0] != "Thesis/Related" {
		t.Errorf("collections = %v", paper.Collections)
	}
	if len(paper.Tags) != 1 || paper.Tags[0] != "to-read" {
		t.Errorf("tags = %v", paper.Tags)
	}
	if len(paper.Notes) != 2 || paper.Notes[0] != "<p>my note</p>" || !zotero.IsHighlightsNote(paper.Notes[1]) ||
		!strings.Contains(paper.Notes[1], "the engine weaves") || !strings.Contains(paper.Notes[1], "key idea") {
		t.Errorf("notes = %q", paper.Notes)
	}
	if !strings.Contains(string(read("README.txt")), "Zotero") {
		t.Error("README missing")
	}
}
