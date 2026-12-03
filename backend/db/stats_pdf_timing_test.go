package db

import (
	"fmt"
	"testing"
)

// A stuck PDF is reported as an outlier and kept out of the averages, and a
// row from before the finer phases has its remainder counted as indexing.
func TestPdfTimingFiltersOutliers(t *testing.T) {
	requireTestDB(t)
	const userID = "pdf-timing-test-user"
	DB.Exec(`DELETE FROM documents WHERE user_id = $1`, userID)
	defer DB.Exec(`DELETE FROM documents WHERE user_id = $1`, userID)

	insert := func(id string, total, queue, fetch, wait, extr, meta, embed, index int) {
		t.Helper()
		if _, err := DB.Exec(`
			INSERT INTO documents (id, file_name, user_id, user_name, processing_duration_ms, queue_duration_ms,
			    fetch_duration_ms, parser_wait_ms, extraction_duration_ms, metadata_duration_ms,
			    embedding_duration_ms, indexing_duration_ms)
			VALUES ($1, $2, $3, 'Timing Test', $4, $5, $6, $7, $8, $9, $10, $11)`,
			id, id+".pdf", userID, total, queue, fetch, wait, extr, meta, embed, index); err != nil {
			t.Fatalf("seeding %s: %v", id, err)
		}
	}
	// Ten ordinary ingests of 10 s each, split across every phase.
	for i := range 10 {
		insert(fmt.Sprintf("d0c71111-0000-4000-8000-%012d", i), 10000, 1000, 500, 500, 2000, 1000, 3000, 2000)
	}
	// One PDF that sat for an hour in extraction.
	insert("d0c72222-0000-4000-8000-000000000001", 3_600_000, 1000, 500, 500, 3_590_000, 1000, 3000, 4000)

	stats, err := GetDashboardStats()
	if err != nil {
		t.Fatalf("GetDashboardStats: %v", err)
	}
	pt := stats.PdfTiming
	if pt.Outliers < 1 {
		t.Fatalf("outliers = %d, want the stuck PDF flagged", pt.Outliers)
	}
	// Other documents in the shared test database may be present, so only
	// check that the hour-long parse did not leak into the averages.
	if pt.Avg.ExtractionMs > 60_000 {
		t.Errorf("average extraction %d ms includes the outlier", pt.Avg.ExtractionMs)
	}
	var today *DailyLatencyBreakdown
	for i := range stats.DailyLatencyBreakdown {
		today = &stats.DailyLatencyBreakdown[i]
	}
	if today == nil || today.Outliers < 1 || today.ExtractionMs > 60_000 {
		t.Errorf("today's breakdown = %+v, want the outlier excluded and counted", today)
	}
}

func TestPdfTimingLegacyRemainderIsIndexing(t *testing.T) {
	requireTestDB(t)
	const userID = "pdf-timing-legacy-user"
	DB.Exec(`DELETE FROM documents WHERE user_id = $1`, userID)
	defer DB.Exec(`DELETE FROM documents WHERE user_id = $1`, userID)

	id := "d0c73333-0000-4000-8000-000000000001"
	if _, err := DB.Exec(`
		INSERT INTO documents (id, file_name, user_id, processing_duration_ms, queue_duration_ms, extraction_duration_ms)
		VALUES ($1, 'legacy.pdf', $2, 9000, 2000, 3000)`, id, userID); err != nil {
		t.Fatal(err)
	}
	var indexing int
	if err := DB.QueryRow(ingestTimingCTE+` SELECT indexing_ms FROM flagged WHERE id = $1`, id).Scan(&indexing); err != nil {
		t.Fatal(err)
	}
	if indexing != 4000 {
		t.Errorf("legacy indexing = %d, want 4000 (total - queue - extraction)", indexing)
	}
}
