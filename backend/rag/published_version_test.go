package rag

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/Jumpst3r/amberglow/backend/db"
)

const pvOwner = "published-version@example.com"

func seedPreprint(t *testing.T, id string) {
	t.Helper()
	if _, err := db.DB.Exec(`
		INSERT INTO documents (id, file_name, description, authors, user_id, user_name, is_research_paper,
		                       dblp_rec, venue, pub_year, doi, raw_bibtex, citation_key, raw_csl)
		VALUES ($1::uuid, 'x.pdf', 'Rolling Nearby Grouping Screening Through Estimated Modularity',
		        'Lina Okafor, Tomas Berg', $2, 'Test', TRUE,
		        'journals/corr/abs-2301-99999', 'CoRR', '2023', '10.48550/arxiv.2301.99999',
		        '@article{Wang2023stream, title={Rolling}}', 'Wang2023stream', '{"title":"x"}')`,
		id, pvOwner); err != nil {
		t.Fatalf("seed: %v", err)
	}
}

func TestPublishedVersion_FoundAcceptedKeepingCiteKey(t *testing.T) {
	requireCrossrefTestDB(t)
	withTestDblpIndex(t)
	db.DB.Exec(`DELETE FROM documents WHERE user_id = $1`, pvOwner)
	t.Cleanup(func() { db.DB.Exec(`DELETE FROM documents WHERE user_id = $1`, pvOwner) })
	var refreshedFor string
	prev := refreshAfterUpgrade
	refreshAfterUpgrade = func(_, _, doi string) { refreshedFor = doi }
	t.Cleanup(func() { refreshAfterUpgrade = prev })

	id := "dddddddd-0000-0000-0000-000000000001"
	seedPreprint(t, id)

	if n := CheckPreprintVersions(); n < 1 {
		t.Fatalf("CheckPreprintVersions found %d, want the journal version", n)
	}
	v, err := db.GetPublishedVersion(id)
	if err != nil || v == nil {
		t.Fatalf("published version = %v, %v", v, err)
	}
	if v.DblpRec != "journals/jsds/OkaforBB24" || v.Year != "2024" || v.Venue == "" {
		t.Errorf("published version = %+v, want the 2024 journal record", v)
	}
	// Checked papers are not claimed again inside the interval.
	if again, _ := db.ClaimPreprintsForVersionCheck(1000, publishedVersionInterval); containsCandidate(again, id) {
		t.Error("the same preprint was claimed twice within a week")
	}

	if err := UpgradeToPublishedVersion(context.Background(), id, pvOwner); err != nil {
		t.Fatalf("upgrade: %v", err)
	}
	doc, err := db.GetDocument(id)
	if err != nil {
		t.Fatal(err)
	}
	if doc.DblpRec != "journals/jsds/OkaforBB24" || doc.Venue == "CoRR" || doc.PubYear != "2024" || doc.Volume != "10" {
		t.Errorf("after upgrade: rec %q venue %q year %q volume %q", doc.DblpRec, doc.Venue, doc.PubYear, doc.Volume)
	}
	if doc.CitationKey != "Wang2023stream" {
		t.Errorf("cite key = %q, want the existing key kept", doc.CitationKey)
	}
	if !strings.EqualFold(doc.DOI, "10.5555/1000003.1000004") {
		t.Errorf("doi = %q, want the journal's", doc.DOI)
	}
	if doc.RawCSL != "" {
		t.Errorf("raw_csl = %q, want the preprint's Crossref record dropped", doc.RawCSL)
	}
	if refreshedFor == "" {
		t.Error("citation data was not refreshed for the new DOI")
	}
	if v, _ := db.GetPublishedVersion(id); v != nil {
		t.Errorf("suggestion still recorded after accepting: %+v", v)
	}
	if err := UpgradeToPublishedVersion(context.Background(), id, pvOwner); !errors.Is(err, ErrNoPublishedVersion) {
		t.Errorf("second upgrade = %v, want ErrNoPublishedVersion", err)
	}
}

func TestPublishedVersion_DismissedIsNotSuggestedAgain(t *testing.T) {
	requireCrossrefTestDB(t)
	withTestDblpIndex(t)
	db.DB.Exec(`DELETE FROM documents WHERE user_id = $1`, pvOwner)
	t.Cleanup(func() { db.DB.Exec(`DELETE FROM documents WHERE user_id = $1`, pvOwner) })

	id := "dddddddd-0000-0000-0000-000000000002"
	seedPreprint(t, id)
	CheckPreprintVersions()
	if v, _ := db.GetPublishedVersion(id); v == nil {
		t.Fatal("no suggestion to dismiss")
	}
	if err := db.DismissPublishedVersion(id); err != nil {
		t.Fatal(err)
	}
	db.DB.Exec(`UPDATE documents SET published_version_checked_at = NULL WHERE id = $1`, id)
	CheckPreprintVersions()
	if v, _ := db.GetPublishedVersion(id); v != nil {
		t.Errorf("dismissed suggestion came back: %+v", v)
	}
}

func TestFindPublishedVersion_NothingButThePreprint(t *testing.T) {
	withTestDblpIndex(t)
	if got := FindPublishedVersion("Rolling Nearby Grouping Screening Through Estimated Modularity", "Lina Okafor", "journals/jsds/OkaforBB24"); got != "" {
		t.Errorf("FindPublishedVersion on the published record itself = %q, want none", got)
	}
}

func containsCandidate(cs []db.PreprintCandidate, id string) bool {
	for _, c := range cs {
		if c.ID == id {
			return true
		}
	}
	return false
}
