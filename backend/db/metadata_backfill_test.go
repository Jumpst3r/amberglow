package db

import (
	"fmt"
	"testing"
)

// seedBackfillFixture inserts one user's papers covering every case the
// missing-metadata query has to separate, and returns a cleanup.
func seedBackfillFixture(t *testing.T, userID string) func() {
	t.Helper()

	docs := []struct {
		id, title, authors, rawBibtex, dblpRec string
		isPaper                                bool
	}{
		// Never matched: the case the backfill exists for.
		{"aaaaaaaa-0000-0000-0000-000000000001",
			"Streaming Local Community Detection", "Meng Wang", "", "", true},
		// Matched once, but the bibtex render failed — a candidate that the
		// pass can resolve from its stored key without searching again.
		{"aaaaaaaa-0000-0000-0000-000000000002",
			"Anomaly Detection in Streams", "Alban Siffer", "", "journals/tbd/WangYBH24", true},
		// Already has metadata: must be left alone.
		{"aaaaaaaa-0000-0000-0000-000000000003",
			"Attention Is All You Need", "Ashish Vaswani", "@inproceedings{x, year = {2017}}", "conf/nips/Vaswani17", true},
		// A @misc placeholder: real enough to fill the column, but it says
		// nothing about the work, so a DBLP record supersedes it.
		{"aaaaaaaa-0000-0000-0000-000000000006",
			"Anomaly Detection in Streams", "Alban Siffer", "@misc{siffer2017anomaly,\n  title = {Anomaly Detection in Streams}\n}", "", true},
		// The same, written the way a hand-edited .bib file often is.
		{"aaaaaaaa-0000-0000-0000-000000000007",
			"Another Untyped Import", "Ann Lee", "  @MISC {lee2020,\n  title = {Another Untyped Import}\n}", "", true},
		// @miscellany is not @misc — the prefix must not be enough to match.
		{"aaaaaaaa-0000-0000-0000-000000000008",
			"A Miscellany", "Ann Lee", "@miscellany{lee2021, title = {A Miscellany}}", "", true},
		// Not a research paper: never searched against DBLP.
		{"aaaaaaaa-0000-0000-0000-000000000004",
			"Q3 Planning Deck", "", "", "", false},
		// No title: there is nothing to search the index by.
		{"aaaaaaaa-0000-0000-0000-000000000005",
			"", "Anon", "", "", true},
	}
	for _, d := range docs {
		if _, err := DB.Exec(`
			INSERT INTO documents (id, file_name, description, authors, raw_bibtex, dblp_rec, is_research_paper, user_id, user_name)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, 'Test User')`,
			d.id, d.id+".pdf", d.title, d.authors, d.rawBibtex, d.dblpRec, d.isPaper, userID); err != nil {
			t.Fatalf("seeding %q: %v", d.id, err)
		}
	}

	return func() { DB.Exec(`DELETE FROM documents WHERE user_id = $1`, userID) }
}

// TestListResearchPapersMissingMetadata pins down which papers a backfill run
// picks up. The selection is the whole feature: too wide and it overwrites
// metadata someone curated by hand, too narrow and the papers it exists for
// stay missing.
func TestListResearchPapersMissingMetadata(t *testing.T) {
	requireTestDB(t)
	const userID = "backfill-test@example.com"

	// The queries are global, so measure the seeded rows as a delta against
	// whatever else the test database happens to hold.
	before, err := CountResearchPapersMissingMetadata()
	if err != nil {
		t.Fatalf("CountResearchPapersMissingMetadata: %v", err)
	}

	cleanup := seedBackfillFixture(t, userID)
	defer cleanup()

	docs, err := ListResearchPapersMissingMetadata()
	if err != nil {
		t.Fatalf("ListResearchPapersMissingMetadata: %v", err)
	}
	got := map[string]Document{}
	for _, d := range docs {
		if d.UserID == userID {
			got[d.ID] = d
		}
	}

	want := map[string]string{ // candidate ID -> the dblp_rec it should carry
		"aaaaaaaa-0000-0000-0000-000000000001": "",
		"aaaaaaaa-0000-0000-0000-000000000002": "journals/tbd/WangYBH24",
		"aaaaaaaa-0000-0000-0000-000000000006": "",
		"aaaaaaaa-0000-0000-0000-000000000007": "",
	}
	for id, wantRec := range want {
		d, ok := got[id]
		if !ok {
			t.Errorf("paper %s is missing metadata but was not selected", id)
			continue
		}
		if d.DblpRec != wantRec {
			t.Errorf("paper %s: dblp_rec = %q, want %q", id, d.DblpRec, wantRec)
		}
		if d.Description == "" {
			t.Errorf("paper %s: title was not selected; the index is searched by title", id)
		}
	}
	for _, id := range []string{
		"aaaaaaaa-0000-0000-0000-000000000006",
		"aaaaaaaa-0000-0000-0000-000000000007",
	} {
		// The pass reads the placeholder's cite key off this column, so a row
		// that arrives without it would silently rename the entry.
		if got[id].RawBibtex == "" {
			t.Errorf("paper %s: the existing entry was not selected", id)
		}
	}
	for _, id := range []string{
		"aaaaaaaa-0000-0000-0000-000000000003", // a real, typed entry
		"aaaaaaaa-0000-0000-0000-000000000004", // not a research paper
		"aaaaaaaa-0000-0000-0000-000000000005", // no title
		"aaaaaaaa-0000-0000-0000-000000000008", // @miscellany, not @misc
	} {
		if _, ok := got[id]; ok {
			t.Errorf("paper %s should not be a backfill candidate", id)
		}
	}

	after, err := CountResearchPapersMissingMetadata()
	if err != nil {
		t.Fatalf("CountResearchPapersMissingMetadata: %v", err)
	}
	if delta := after - before; delta != len(want) {
		t.Errorf("candidate count rose by %d, want %d — the count and the list must select the same set",
			delta, len(want))
	}
}

// TestMarkDblpChecked covers the recheck that came up empty: the attempt is
// recorded, and the paper's existing match is not disturbed.
func TestMarkDblpChecked(t *testing.T) {
	requireTestDB(t)
	const userID = "backfill-checked-test@example.com"
	const id = "bbbbbbbb-0000-0000-0000-000000000001"

	if _, err := DB.Exec(`
		INSERT INTO documents (id, file_name, description, dblp_rec, is_research_paper, user_id, user_name)
		VALUES ($1, 'p.pdf', 'A Paper', 'conf/x/Y24', TRUE, $2, 'Test User')`, id, userID); err != nil {
		t.Fatalf("seeding: %v", err)
	}
	defer DB.Exec(`DELETE FROM documents WHERE user_id = $1`, userID)

	if err := MarkDblpChecked(id); err != nil {
		t.Fatalf("MarkDblpChecked: %v", err)
	}

	doc, err := GetDocument(id)
	if err != nil {
		t.Fatalf("GetDocument: %v", err)
	}
	if doc.DblpCheckedAt == nil {
		t.Error("dblp_checked_at was not set; an empty recheck must still record that it happened")
	}
	if doc.DblpRec != "conf/x/Y24" {
		t.Errorf("dblp_rec = %q, want it left untouched", doc.DblpRec)
	}
}

// seedCitationFixture inserts one user's papers covering every case the
// reference and cited-by candidate queries have to separate, and returns a
// cleanup. The reference and citer rows cascade with the documents.
func seedCitationFixture(t *testing.T, userID string) func() {
	t.Helper()

	docs := []struct {
		id, doi       string
		isPaper       bool
		refs          int
		citationCount *int
		citingPapers  int
	}{
		// Nothing fetched yet: a candidate for both citation stages.
		{"dddddddd-0000-0000-0000-000000000001", "10.1000/none", true, 0, nil, 0},
		// Four references is under the bar, so the bibliography is re-asked —
		// but a fetched count of zero is a complete answer about its citers.
		{"dddddddd-0000-0000-0000-000000000002", "10.1000/sparse", true, 4, intPtr(0), 0},
		// Enough references, but a count that claims citers with no cached
		// list: the discovery feed cannot see them, so the list is re-fetched.
		{"dddddddd-0000-0000-0000-000000000003", "10.1000/nolist", true, 5, intPtr(3), 0},
		// Complete on both counts: left alone.
		{"dddddddd-0000-0000-0000-000000000004", "10.1000/full", true, 6, intPtr(2), 1},
		// No DOI: neither index can be asked, so it is not a candidate for
		// either stage however empty its citation data is.
		{"dddddddd-0000-0000-0000-000000000005", "", true, 0, nil, 0},
		// Not a research paper: out of scope entirely.
		{"dddddddd-0000-0000-0000-000000000006", "10.1000/deck", false, 0, nil, 0},
	}
	for _, d := range docs {
		if _, err := DB.Exec(`
			INSERT INTO documents (id, file_name, description, doi, is_research_paper, user_id, user_name,
				citation_count, citation_count_fetched_at)
			VALUES ($1, $2, 'A Paper', $3, $4, $5, 'Test User', $6,
				CASE WHEN $6::int IS NULL THEN NULL ELSE NOW() END)`,
			d.id, d.id+".pdf", d.doi, d.isPaper, userID, d.citationCount); err != nil {
			t.Fatalf("seeding %q: %v", d.id, err)
		}
		for i := 0; i < d.refs; i++ {
			if _, err := DB.Exec(`
				INSERT INTO document_citations (document_id, raw_reference) VALUES ($1, $2)`,
				d.id, fmt.Sprintf("reference %d", i)); err != nil {
				t.Fatalf("seeding a reference for %q: %v", d.id, err)
			}
		}
		for i := 0; i < d.citingPapers; i++ {
			if _, err := DB.Exec(`
				INSERT INTO citing_papers (document_id, citing_doi) VALUES ($1, $2)`,
				d.id, fmt.Sprintf("10.2000/citer%d", i)); err != nil {
				t.Fatalf("seeding a citer for %q: %v", d.id, err)
			}
		}
	}

	return func() { DB.Exec(`DELETE FROM documents WHERE user_id = $1`, userID) }
}

func intPtr(v int) *int { return &v }

// TestListResearchPapersWithSparseReferences pins down which papers the
// backfill's reference stage re-asks the citation sources about: too wide and
// every run re-fetches the whole library, too narrow and the bibliographies a
// partial fetch left behind stay thin forever.
func TestListResearchPapersWithSparseReferences(t *testing.T) {
	requireTestDB(t)
	const userID = "sparse-refs-test@example.com"

	before, err := CountResearchPapersWithSparseReferences(MinReferencesForComplete)
	if err != nil {
		t.Fatalf("CountResearchPapersWithSparseReferences: %v", err)
	}

	defer seedCitationFixture(t, userID)()

	docs, err := ListResearchPapersWithSparseReferences(MinReferencesForComplete)
	if err != nil {
		t.Fatalf("ListResearchPapersWithSparseReferences: %v", err)
	}
	got := map[string]Document{}
	for _, d := range docs {
		if d.UserID == userID {
			got[d.ID] = d
		}
	}

	want := []string{
		"dddddddd-0000-0000-0000-000000000001", // no references at all
		"dddddddd-0000-0000-0000-000000000002", // four, one short of the bar
	}
	for _, id := range want {
		d, ok := got[id]
		if !ok {
			t.Errorf("paper %s is below the reference bar but was not selected", id)
			continue
		}
		if d.DOI == "" {
			t.Errorf("paper %s: DOI was not selected; it is the only key the indexes are asked by", id)
		}
	}
	for _, id := range []string{
		"dddddddd-0000-0000-0000-000000000003", // exactly at the bar
		"dddddddd-0000-0000-0000-000000000004", // above it
		"dddddddd-0000-0000-0000-000000000005", // no DOI: nothing to look up
		"dddddddd-0000-0000-0000-000000000006", // not a research paper
	} {
		if _, ok := got[id]; ok {
			t.Errorf("paper %s should not be a reference candidate", id)
		}
	}

	after, err := CountResearchPapersWithSparseReferences(MinReferencesForComplete)
	if err != nil {
		t.Fatalf("CountResearchPapersWithSparseReferences: %v", err)
	}
	if delta := after - before; delta != len(want) {
		t.Errorf("candidate count rose by %d, want %d — the count and the list must select the same set",
			delta, len(want))
	}
}

// TestListResearchPapersMissingCitedBy covers the other half of the selection:
// a count that was never fetched and a count with no cached citer list are both
// gaps, while a fetched count of zero is an answer.
func TestListResearchPapersMissingCitedBy(t *testing.T) {
	requireTestDB(t)
	const userID = "cited-by-test@example.com"

	before, err := CountResearchPapersMissingCitedBy()
	if err != nil {
		t.Fatalf("CountResearchPapersMissingCitedBy: %v", err)
	}

	defer seedCitationFixture(t, userID)()

	docs, err := ListResearchPapersMissingCitedBy()
	if err != nil {
		t.Fatalf("ListResearchPapersMissingCitedBy: %v", err)
	}
	got := map[string]bool{}
	for _, d := range docs {
		if d.UserID == userID {
			got[d.ID] = true
			if d.DOI == "" {
				t.Errorf("paper %s: DOI was not selected", d.ID)
			}
		}
	}

	want := []string{
		"dddddddd-0000-0000-0000-000000000001", // never fetched
		"dddddddd-0000-0000-0000-000000000003", // cited, but no citer list cached
	}
	for _, id := range want {
		if !got[id] {
			t.Errorf("paper %s is missing cited-by data but was not selected", id)
		}
	}
	for _, id := range []string{
		"dddddddd-0000-0000-0000-000000000002", // fetched, genuinely uncited
		"dddddddd-0000-0000-0000-000000000004", // count and citer list both cached
		"dddddddd-0000-0000-0000-000000000005", // no DOI
		"dddddddd-0000-0000-0000-000000000006", // not a research paper
	} {
		if got[id] {
			t.Errorf("paper %s should not be a cited-by candidate", id)
		}
	}

	after, err := CountResearchPapersMissingCitedBy()
	if err != nil {
		t.Fatalf("CountResearchPapersMissingCitedBy: %v", err)
	}
	if delta := after - before; delta != len(want) {
		t.Errorf("candidate count rose by %d, want %d — the count and the list must select the same set",
			delta, len(want))
	}
}

// TestGetMetadataStatsCitationCoverage checks that the dashboard's coverage
// numbers put each paper in exactly one bucket per group, and that the buckets
// agree with what the backfill stages would pick up: a paper the graph calls
// incomplete is one a run has work to do on.
func TestGetMetadataStatsCitationCoverage(t *testing.T) {
	requireTestDB(t)
	const userID = "metadata-stats-test@example.com"

	before, err := GetMetadataStats()
	if err != nil {
		t.Fatalf("GetMetadataStats: %v", err)
	}

	defer seedCitationFixture(t, userID)()

	after, err := GetMetadataStats()
	if err != nil {
		t.Fatalf("GetMetadataStats: %v", err)
	}

	if after.MinReferences != MinReferencesForComplete {
		t.Errorf("min_references = %d, want %d", after.MinReferences, MinReferencesForComplete)
	}

	deltas := []struct {
		name      string
		got, want int
	}{
		{"total", after.Total - before.Total, 5},
		{"no_doi", after.NoDOI - before.NoDOI, 1},
		{"with_doi", after.WithDOI - before.WithDOI, 4},
		{"references_missing", after.ReferencesMissing - before.ReferencesMissing, 1},
		{"references_sparse", after.ReferencesSparse - before.ReferencesSparse, 1},
		{"references_complete", after.ReferencesComplete - before.ReferencesComplete, 2},
		{"cited_by_missing", after.CitedByMissing - before.CitedByMissing, 1},
		{"cited_by_partial", after.CitedByPartial - before.CitedByPartial, 1},
		{"cited_by_complete", after.CitedByComplete - before.CitedByComplete, 2},
	}
	for _, d := range deltas {
		if d.got != d.want {
			t.Errorf("%s rose by %d, want %d", d.name, d.got, d.want)
		}
	}

	// Each group has to partition its papers: a paper counted twice, or not at
	// all, makes the graph lie about how much is left to do.
	if sum := after.NoDOI + after.WithDOI; sum != after.Total {
		t.Errorf("no_doi + with_doi = %d, want total %d", sum, after.Total)
	}
	if sum := after.ReferencesMissing + after.ReferencesSparse + after.ReferencesComplete; sum != after.WithDOI {
		t.Errorf("reference buckets sum to %d, want with_doi %d", sum, after.WithDOI)
	}
	if sum := after.CitedByMissing + after.CitedByPartial + after.CitedByComplete; sum != after.WithDOI {
		t.Errorf("cited-by buckets sum to %d, want with_doi %d", sum, after.WithDOI)
	}
	if sum := after.IncompleteMetadata + after.CompleteMetadata; sum != after.WithDOI {
		t.Errorf("bibliographic buckets sum to %d, want with_doi %d", sum, after.WithDOI)
	}
}

// TestNoRecordDefinition pins down what the dashboard calls "missing
// metadata": no typed BibTeX entry and no Crossref record. A paper DBLP does
// not cover but Crossref does is complete; a Crossref "not found" marker is not
// a record.
func TestNoRecordDefinition(t *testing.T) {
	requireTestDB(t)
	const userID = "no-record-test@example.com"
	docs := []struct {
		id, doi, bibtex, csl string
		missing              bool
	}{
		{"dddddddd-0000-0000-0000-000000000001", "", "", "", true},
		{"dddddddd-0000-0000-0000-000000000002", "10.1287/orsc.3.3.398", "", `{"type":"article-journal","title":"The Duality of Technology"}`, false},
		{"dddddddd-0000-0000-0000-000000000003", "10.1/unknown", "", "{}", true},
		{"dddddddd-0000-0000-0000-000000000004", "", "@misc{k, title={T}}", "", true},
		{"dddddddd-0000-0000-0000-000000000005", "10.1/x", "@misc{k, title={T}}", `{"type":"article-journal"}`, false},
		{"dddddddd-0000-0000-0000-000000000006", "10.1/y", "@article{k, title={T}}", "", false},
	}
	for _, d := range docs {
		if _, err := DB.Exec(`
			INSERT INTO documents (id, file_name, description, authors, doi, raw_bibtex, raw_csl, is_research_paper, user_id, user_name)
			VALUES ($1, $2, 'Some Title', 'A Author', $3, $4, $5, TRUE, $6, 'Test User')`,
			d.id, d.id+".pdf", d.doi, d.bibtex, d.csl, userID); err != nil {
			t.Fatalf("seeding %s: %v", d.id, err)
		}
	}
	defer DB.Exec(`DELETE FROM documents WHERE user_id = $1`, userID)

	listed := map[string]bool{}
	rows, err := DB.Query(`SELECT id FROM documents WHERE user_id = $1 AND `+noRecordWhere, userID)
	if err != nil {
		t.Fatalf("listing no-record papers: %v", err)
	}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			t.Fatalf("scan: %v", err)
		}
		listed[id] = true
	}
	rows.Close()

	stats, err := GetDashboardStats()
	if err != nil {
		t.Fatalf("GetDashboardStats: %v", err)
	}
	if stats.MissingMetadataCount < len(listed) {
		t.Errorf("missing_metadata_count %d, want at least the %d seeded here", stats.MissingMetadataCount, len(listed))
	}
	for _, d := range docs {
		if listed[d.id] != d.missing {
			t.Errorf("%s listed=%v, want %v", d.id, listed[d.id], d.missing)
		}
	}

	ms, err := GetMetadataStats()
	if err != nil {
		t.Fatalf("GetMetadataStats: %v", err)
	}
	if sum := ms.IncompleteMetadata + ms.CompleteMetadata; sum != ms.WithDOI {
		t.Errorf("bibliographic buckets sum to %d, want with_doi %d", sum, ms.WithDOI)
	}
}

// TestTitleLookupCandidates covers the papers the title search works on: no
// DOI, a title, and no answered search in the retry window.
func TestTitleLookupCandidates(t *testing.T) {
	requireTestDB(t)
	const userID = "title-lookup-test@example.com"
	seed := func(id, title, doi string, lookedUp string, paper bool) {
		t.Helper()
		if _, err := DB.Exec(`
			INSERT INTO documents (id, file_name, description, doi, is_research_paper, user_id, user_name, doi_lookup_at)
			VALUES ($1, $2, $3, $4, $5, $6, 'Test User', `+lookedUp+`)`,
			id, id+".pdf", title, doi, paper, userID); err != nil {
			t.Fatalf("seeding %s: %v", id, err)
		}
	}
	const (
		fresh   = "eeeeeeee-0000-0000-0000-000000000001"
		stale   = "eeeeeeee-0000-0000-0000-000000000002"
		recent  = "eeeeeeee-0000-0000-0000-000000000003"
		hasDOI  = "eeeeeeee-0000-0000-0000-000000000004"
		noTitle = "eeeeeeee-0000-0000-0000-000000000005"
		notPap  = "eeeeeeee-0000-0000-0000-000000000006"
	)
	seed(fresh, "The Duality of Technology", "", "NULL", true)
	seed(stale, "An Old Search", "", "NOW() - INTERVAL '40 days'", true)
	seed(recent, "A Recent Search", "", "NOW() - INTERVAL '2 days'", true)
	seed(hasDOI, "Has A DOI", "10.1/x", "NULL", true)
	seed(noTitle, "", "", "NULL", true)
	seed(notPap, "Meeting Notes", "", "NULL", false)
	const (
		dblpPaper  = "eeeeeeee-0000-0000-0000-000000000007"
		typedEntry = "eeeeeeee-0000-0000-0000-000000000008"
		miscEntry  = "eeeeeeee-0000-0000-0000-000000000009"
	)
	seed(dblpPaper, "A USENIX Paper Without A DOI", "", "NULL", true)
	seed(typedEntry, "An Imported Book", "", "NULL", true)
	seed(miscEntry, "An Untyped Import", "", "NULL", true)
	DB.Exec(`UPDATE documents SET dblp_rec = 'conf/uss/X24', raw_bibtex = '@inproceedings{x, title={A}}' WHERE id = $1`, dblpPaper)
	DB.Exec(`UPDATE documents SET raw_bibtex = '@book{b, title={B}}' WHERE id = $1`, typedEntry)
	DB.Exec(`UPDATE documents SET raw_bibtex = '@misc{m, title={C}}' WHERE id = $1`, miscEntry)
	defer DB.Exec(`DELETE FROM documents WHERE user_id = $1`, userID)

	docs, err := ListResearchPapersForTitleLookup()
	if err != nil {
		t.Fatalf("ListResearchPapersForTitleLookup: %v", err)
	}
	got := map[string]bool{}
	for _, d := range docs {
		if d.UserID == userID {
			got[d.ID] = true
		}
	}
	// A DBLP match or a typed entry is authoritative and never searched; a
	// @misc placeholder is not.
	want := map[string]bool{fresh: true, stale: true, miscEntry: true}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("candidates = %v, want %v", got, want)
	}

	if err := MarkDOILookup(fresh); err != nil {
		t.Fatalf("MarkDOILookup: %v", err)
	}
	docs, _ = ListResearchPapersForTitleLookup()
	for _, d := range docs {
		if d.ID == fresh {
			t.Fatal("a paper just looked up is still a candidate")
		}
	}
}
