package db

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/google/uuid"
)

// TestChunkStats tallies chunks, pages and sizes per document and per account
// against the embedding limit, and lists the documents stored unembedded.
func TestChunkStats(t *testing.T) {
	requireTestDB(t)
	user := "chunk-stats-" + uuid.NewString() + "@example.org"
	t.Cleanup(func() { DB.Exec(`DELETE FROM documents WHERE user_id = $1`, user) })

	const secret = "SECRET-TITLE-should-never-appear"
	insert := func(chunks, pages int, bytes int64, blob, skipped, state string) string {
		t.Helper()
		var id string
		if err := DB.QueryRow(`
			INSERT INTO documents (file_name, description, authors, user_id, chunk_count, page_count,
			                       file_size_bytes, pdf_blob_name, embedding_skipped, import_state)
			VALUES ($1, $1, $1, $2, $3, $4, $5, $6, $7, $8) RETURNING id::text`,
			secret, user, chunks, pages, bytes, blob, skipped, state).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	small := insert(10, 5, 500_000, "b1", "", "")
	nearLimit := insert(1900, 900, 30<<20, "b2", "", "")
	tooLarge := insert(0, 4000, 80<<20, "b3", EmbeddingSkippedTooLarge, "")
	unexplained := insert(0, 3, 200_000, "b4", "", "")
	insert(0, 0, 0, "", "", "")                    // a reference without a PDF
	insert(0, 0, 0, "", "", ImportStatePDFPending) // its PDF is on its way
	insert(0, 0, 0, "", "", ImportStateWriting)    // not yet in any library

	s, err := GetChunkStats(2000, 1000, 1000)
	if err != nil {
		t.Fatal(err)
	}
	if s.Threshold != 2000 || s.NearLimitAt != 1600 {
		t.Fatalf("threshold = %d, near = %d", s.Threshold, s.NearLimitAt)
	}

	var u *ChunkUserRow
	for i := range s.TopUsers {
		if s.TopUsers[i].UserID == user {
			u = &s.TopUsers[i]
		}
	}
	if u == nil {
		t.Fatalf("user missing from %+v", s.TopUsers)
	}
	want := ChunkUserRow{UserID: user, Documents: 6, WithPDF: 4, Chunks: 1910, MeanChunks: 955, MaxChunks: 1900,
		NotEmbedded: 2, TooLarge: 1, Bytes: 500_000 + 30<<20 + 80<<20 + 200_000, Pages: 5 + 900 + 4000 + 3}
	if *u != want {
		t.Fatalf("user row = %+v\nwant       %+v", *u, want)
	}

	has := func(rows []ChunkDocRow, id string) bool {
		for _, r := range rows {
			if r.ID == id {
				return true
			}
		}
		return false
	}
	if !has(s.LargestDocs, nearLimit) || !has(s.LargestDocs, small) || has(s.LargestDocs, tooLarge) {
		t.Fatalf("largest = %+v", s.LargestDocs)
	}
	if !has(s.NotEmbedded, tooLarge) || !has(s.NotEmbedded, unexplained) || has(s.NotEmbedded, small) {
		t.Fatalf("not embedded = %+v", s.NotEmbedded)
	}
	sm := s.Summary
	if sm.TooLarge < 1 || sm.Unexplained < 1 || sm.NearLimit < 1 || sm.Importing < 1 || sm.NoPDF < 1 {
		t.Fatalf("summary = %+v", sm)
	}
	var top int
	for _, b := range s.ChunkHist {
		if b.Min == 1501 && b.Max == 2000 {
			top = b.Count
		}
	}
	if top < 1 || len(s.ChunkHist) != 8 || len(s.SizeHist) != 6 {
		t.Fatalf("chunk hist = %+v, size hist = %+v", s.ChunkHist, s.SizeHist)
	}

	// Metadata only: nothing a user wrote or uploaded comes back.
	body, _ := json.Marshal(s)
	if strings.Contains(string(body), secret) {
		t.Fatal("chunk stats leak a document's title or file name")
	}
}
