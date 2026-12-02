package rag

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/rag/dblpidx"
)

// withTestDblpIndex builds an index from testdata/dblp-sample.xml, publishes it
// into a temporary directory and points the package's lookups at it for the
// duration of the test.
func withTestDblpIndex(t *testing.T) {
	t.Helper()

	f, err := os.Open("testdata/dblp-sample.xml")
	if err != nil {
		t.Fatalf("open sample: %v", err)
	}
	defer f.Close()

	dir := t.TempDir()
	const version = "test"
	file := "dblp-" + version + ".sqlite"
	stats, err := dblpidx.Build(context.Background(), f, filepath.Join(dir, file), version, nil)
	if err != nil {
		t.Fatalf("build index: %v", err)
	}
	if err := dblpidx.WriteManifest(dir, &dblpidx.Manifest{
		SchemaVersion: dblpidx.SchemaVersion,
		Version:       version,
		File:          file,
		Records:       stats.Records,
	}); err != nil {
		t.Fatalf("publish manifest: %v", err)
	}

	store := dblpidx.NewStore(dir)
	if err := store.Reload(); err != nil {
		t.Fatalf("load index: %v", err)
	}

	previous := dblpStore
	dblpStore = store
	t.Cleanup(func() { dblpStore = previous })
}

// TestBestDblpMatchPrefersFormalPublication covers the selection rule that
// matters most in practice: a paper that exists both as a preprint and as a
// published version resolves to the published one.
func TestBestDblpMatchPrefersFormalPublication(t *testing.T) {
	withTestDblpIndex(t)

	got := BestDblpMatch(
		"Rolling Nearby Grouping Screening Through Estimated Modularity",
		"Lina Okafor, Tomas Berg")
	if got != "journals/jsds/OkaforBB24" {
		t.Errorf("BestDblpMatch = %q, want journals/jsds/OkaforBB24", got)
	}
}

// TestBestDblpMatchTitleFromPDF uses the title as a PDF extractor tends to
// yield it — different case, a trailing period, and the accented author name
// flattened — and expects the record to be found anyway.
func TestBestDblpMatchTitleFromPDF(t *testing.T) {
	withTestDblpIndex(t)

	got := BestDblpMatch(
		"OUTLIER SCREENING IN SENSORS WITH MAXIMAL RANGE MODELS.",
		"Ilse Varnholm and Jean-Marc Delorme and Mireille Vaudoet")
	if got != "conf/fds/VarnholmDV17" {
		t.Errorf("BestDblpMatch = %q, want conf/fds/VarnholmDV17", got)
	}
}

// TestBestDblpMatchRejectsDifferentAuthors verifies the author-overlap gate:
// the title is right but the paper is not this one.
func TestBestDblpMatchRejectsDifferentAuthors(t *testing.T) {
	withTestDblpIndex(t)

	if got := BestDblpMatch(
		"Outlier Screening in Sensors with Maximal Range Models",
		"Ada Lovelace, Grace Hopper, Barbara Liskov"); got != "" {
		t.Errorf("BestDblpMatch = %q, want no match for a different author list", got)
	}
}

// TestBestDblpMatchSkipsCodeArtifacts verifies that an artifact record is never
// returned as the match for a paper.
func TestBestDblpMatchSkipsCodeArtifacts(t *testing.T) {
	withTestDblpIndex(t)

	if got := BestDblpMatch("Artifact for Outlier Screening in Sensors", "Some Author"); got != "" {
		t.Errorf("BestDblpMatch = %q, want no match for an artifact record", got)
	}
}

func TestBestDblpMatchNoResults(t *testing.T) {
	withTestDblpIndex(t)

	if got := BestDblpMatch("Zygomorphic Quintessence of Nonexistent Bibliography", "Nobody"); got != "" {
		t.Errorf("BestDblpMatch = %q, want no match", got)
	}
}

// TestDblpWithoutIndex verifies that an unmounted or not-yet-built index
// degrades to "no match" rather than failing ingestion — and, since there is no
// online path any more, that nothing tries to reach the network.
func TestDblpWithoutIndex(t *testing.T) {
	previous := dblpStore
	dblpStore = nil
	t.Cleanup(func() { dblpStore = previous })

	if got := BestDblpMatch("Outlier Screening in Sensors with Maximal Range Models", "Ilse Varnholm"); got != "" {
		t.Errorf("BestDblpMatch = %q, want no match without an index", got)
	}
	if _, _, _, err := LookupDblpBibtex("conf/fds/VarnholmDV17"); err == nil {
		t.Error("expected an error from LookupDblpBibtex without an index")
	}
}

// TestLookupDblpBibtexConference checks the fields ingestion actually stores:
// the venue comes from the crossref'd proceedings record, not from the paper's
// own short booktitle tag.
func TestLookupDblpBibtexConference(t *testing.T) {
	withTestDblpIndex(t)

	meta, raw, rec, err := LookupDblpBibtex("conf/fds/VarnholmDV17")
	if err != nil {
		t.Fatalf("LookupDblpBibtex: %v", err)
	}
	if meta.VenueType != "conference" {
		t.Errorf("VenueType = %q, want conference", meta.VenueType)
	}
	if !strings.HasPrefix(meta.Venue, "Proceedings of the 23rd XYZ FDS") {
		t.Errorf("Venue = %q, want the full proceedings title", meta.Venue)
	}
	if meta.PubYear != "2017" {
		t.Errorf("PubYear = %q, want 2017", meta.PubYear)
	}
	if meta.Pages != "1067--1075" {
		t.Errorf("Pages = %q, want 1067--1075", meta.Pages)
	}
	if meta.DOI != "10.5555/1000001.1000002" {
		t.Errorf("DOI = %q", meta.DOI)
	}
	if meta.Publisher != "XYZ" {
		t.Errorf("Publisher = %q, want XYZ", meta.Publisher)
	}
	if meta.BibtexURL != "https://dblp.org/rec/conf/fds/VarnholmDV17.bib" {
		t.Errorf("BibtexURL = %q", meta.BibtexURL)
	}
	if !strings.HasPrefix(raw, "@inproceedings{DBLP:conf/fds/VarnholmDV17,") {
		t.Errorf("raw bibtex starts %q", raw[:min(len(raw), 60)])
	}

	// The record travels back with the entry so creators can be stored exactly
	// rather than re-parsed out of the string.
	if rec == nil {
		t.Fatal("LookupDblpBibtex returned no record")
	}
	creators := DblpCreators(rec)
	if want := len(rec.Authors) + len(rec.Editors); len(creators) != want {
		t.Fatalf("DblpCreators = %d rows, want %d", len(creators), want)
	}
	first := creators[0]
	if first.Role != db.RoleAuthor || first.Source != db.CreatorSourceDblp {
		t.Errorf("first creator role/source = %q/%q", first.Role, first.Source)
	}
	if first.Given != "Ilse" || first.Family != "Varnholm" {
		t.Errorf("first creator = %q %q, want Ilse Varnholm", first.Given, first.Family)
	}
	// Positions run from zero within each role, so the editors of a crossref'd
	// proceedings record do not push the authors' positions around.
	seen := map[string]int{}
	for _, c := range creators {
		if c.Position != seen[c.Role] {
			t.Errorf("%s at position %d, want %d", c.Role, c.Position, seen[c.Role])
		}
		seen[c.Role]++
	}
}

func TestLookupDblpBibtexRejectsBadKey(t *testing.T) {
	withTestDblpIndex(t)

	if _, _, _, err := LookupDblpBibtex("conf/fds/../../etc/passwd?x=1"); err == nil {
		t.Error("expected a malformed record key to be rejected")
	}
	if _, _, _, err := LookupDblpBibtex("conf/nope/Nobody99"); err == nil {
		t.Error("expected an error for an unknown record key")
	}
}

// An abbreviated list names its first author; "al" is not one, and taking it
// for a surname rejected every DBLP and title-search candidate for papers
// imported as "First et al." (the starter shelf).
func TestAuthorsOverlapAbbreviatedList(t *testing.T) {
	if got := extractSurnames("Rosinol et al."); len(got) != 1 || got[0] != "rosinol" {
		t.Fatalf("extractSurnames = %v; want [rosinol]", got)
	}
	full := []string{"Antoni Rosinol", "Andrew Violette", "Marcus Abate", "Nathan Hughes", "Luca Carlone"}
	if !authorsOverlap("Rosinol et al.", full) {
		t.Error("\"Rosinol et al.\" should overlap the full author list")
	}
	if authorsOverlap("Smith et al.", full) {
		t.Error("\"Smith et al.\" should not overlap an unrelated author list")
	}
}
