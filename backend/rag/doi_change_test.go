package rag

import (
	"context"
	"sort"
	"strings"
	"testing"

	"github.com/Jumpst3r/amberglow/backend/db"
)

// A record of the same title from an unrelated journal, as the title search
// once matched it to "Auto-Encoding Variational Bayes" (UI audit #11). The
// journal and its numbers are made up; only the shape matters.
const unrelatedRecord = `{"type":"article-journal","title":"Auto-Encoding Variational Bayes",
	"container-title":"Example Journal of Applied Sciences","publisher":"Example Publisher Ltd.",
	"volume":"2","issue":"1","page":"33-40","issued":{"date-parts":[[2024,3]]},"DOI":"10.5555/example.v2i1.33"}`

func vaeWithWrongDOI() db.Document {
	return db.Document{
		ID: "dcdcdcdc-0000-0000-0000-000000000001", UserID: "doi-edit@example.com",
		Description: "Auto-Encoding Variational Bayes", Authors: "Diederik P. Kingma, Max Welling",
		DOI: "10.5555/example.v2i1.33", RawCSL: unrelatedRecord,
		Venue: "Example Journal of Applied Sciences", VenueType: "journal", Publisher: "Example Publisher Ltd.",
		Volume: "2", Number: "1", Pages: "33-40", PubYear: "2022", PubDate: "2022-12-10",
		FieldSources: map[string]string{"pub_date": db.FieldSourcePDF, "pub_year": db.FieldSourcePDF},
	}
}

func TestFieldsFromOldRecord(t *testing.T) {
	d := vaeWithWrongDOI()
	got := fieldsFromOldRecord(&d, nil)
	sort.Strings(got)
	if want := "number pages publisher venue venue_type volume"; strings.Join(got, " ") != want {
		t.Errorf("cleared %v, want %s (the year was read off the pages, not the record)", got, want)
	}

	// The owner's pages, earlier or in this edit, and a value marked as the
	// record's even when it no longer matches it.
	d = vaeWithWrongDOI()
	d.FieldSources["pages"] = db.FieldSourceUser
	d.Volume = "3"
	d.FieldSources["volume"] = db.FieldSourceCrossref
	got = fieldsFromOldRecord(&d, map[string]bool{"venue": true})
	sort.Strings(got)
	if want := "number publisher venue_type volume"; strings.Join(got, " ") != want {
		t.Errorf("cleared %v, want %s", got, want)
	}

	// What a DBLP or typed BibTeX entry says stays, though the record agrees.
	d = vaeWithWrongDOI()
	d.DblpRec = "journals/x/Y24"
	d.RawBibtex = "@article{DBLP:journals/x/Y24,\n  journal = {Example Journal of Applied Sciences},\n  volume = {2}\n}"
	got = fieldsFromOldRecord(&d, nil)
	for _, c := range got {
		if c == "venue" || c == "volume" {
			t.Errorf("cleared %s, which the authoritative entry gives", c)
		}
	}

	// A year that is the record's goes; one the owner set stays, date and all.
	d = vaeWithWrongDOI()
	d.PubYear, d.PubDate, d.FieldSources = "2024", "2024-03", nil
	if got := fieldsFromOldRecord(&d, nil); !contains(got, "pub_year") || !contains(got, "pub_date") {
		t.Errorf("cleared %v, want the record's year and date too", got)
	}
	d.FieldSources = map[string]string{"pub_year": db.FieldSourceUser}
	if got := fieldsFromOldRecord(&d, nil); contains(got, "pub_year") || contains(got, "pub_date") {
		t.Errorf("cleared %v, took the owner's year", got)
	}
}

func contains(xs []string, x string) bool {
	for _, v := range xs {
		if v == x {
			return true
		}
	}
	return false
}

func TestForgetOldDOI(t *testing.T) {
	requireCrossrefTestDB(t)
	before := vaeWithWrongDOI()
	t.Cleanup(func() { db.DB.Exec(`DELETE FROM documents WHERE user_id = $1`, before.UserID) })
	if _, err := db.DB.Exec(`INSERT INTO documents (id, file_name, description, authors, user_id, user_name,
		doi, raw_csl, venue, venue_type, publisher, volume, number, pages, pub_year, pub_date, citation_count, citation_count_fetched_at)
		VALUES ($1, 'vae.pdf', $2, $3, $4, 'T', $5, $6, $7, 'journal', $8, '2', '1', '33-40', '2022', '2022-12-10', 187, NOW())`,
		before.ID, before.Description, before.Authors, before.UserID, before.DOI, before.RawCSL, before.Venue, before.Publisher); err != nil {
		t.Fatal(err)
	}
	if err := db.MarkFieldSources(before.ID, []string{"pub_year", "pub_date"}, db.FieldSourcePDF); err != nil {
		t.Fatal(err)
	}
	if err := db.MarkFieldSources(before.ID, []string{"pages"}, db.FieldSourceUser); err != nil {
		t.Fatal(err)
	}
	if _, err := db.DB.Exec(`INSERT INTO document_citations (document_id, raw_reference) VALUES ($1, 'a reference')`, before.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.DB.Exec(`INSERT INTO citing_papers (document_id, citing_doi) VALUES ($1, '10.5555/citer')`, before.ID); err != nil {
		t.Fatal(err)
	}
	refreshed := ""
	prev := refreshAfterUpgrade
	refreshAfterUpgrade = func(_, _, doi string) { refreshed = doi }
	t.Cleanup(func() { refreshAfterUpgrade = prev })

	snapshot, err := db.GetDocument(before.ID)
	if err != nil {
		t.Fatal(err)
	}
	// The same DOI, written differently: nothing happens.
	if err := ForgetOldDOI(context.Background(), snapshot, "https://doi.org/10.5555/EXAMPLE.v2i1.33", nil); err != nil {
		t.Fatal(err)
	}
	if d, _ := db.GetDocument(before.ID); d.Venue == "" || d.RawCSL == "" {
		t.Fatal("an unchanged DOI dropped data")
	}

	// The owner sets the preprint's own DOI.
	if _, err := db.DB.Exec(`UPDATE documents SET doi = '10.48550/arxiv.1312.6114' WHERE id = $1`, before.ID); err != nil {
		t.Fatal(err)
	}
	if err := ForgetOldDOI(context.Background(), snapshot, "10.48550/arXiv.1312.6114", map[string]bool{"doi": true}); err != nil {
		t.Fatal(err)
	}
	d, err := db.GetDocument(before.ID)
	if err != nil {
		t.Fatal(err)
	}
	if d.Venue != "" || d.Publisher != "" || d.Volume != "" || d.Number != "" || d.VenueType != "" || d.RawCSL != "" {
		t.Errorf("the old record's facts stayed: venue %q publisher %q volume %q number %q type %q csl %q",
			d.Venue, d.Publisher, d.Volume, d.Number, d.VenueType, d.RawCSL)
	}
	if d.Pages != "33-40" || d.PubYear != "2022" || d.DOI != "10.48550/arxiv.1312.6114" {
		t.Errorf("kept fields changed: pages %q year %q doi %q", d.Pages, d.PubYear, d.DOI)
	}
	if d.CitationCount != nil {
		t.Errorf("cited-by count kept: %v", *d.CitationCount)
	}
	var refs, citing int
	db.DB.QueryRow(`SELECT COUNT(*) FROM document_citations WHERE document_id = $1`, before.ID).Scan(&refs)
	db.DB.QueryRow(`SELECT COUNT(*) FROM citing_papers WHERE document_id = $1`, before.ID).Scan(&citing)
	if refs != 0 || citing != 0 {
		t.Errorf("references %d, citing papers %d; want both dropped", refs, citing)
	}
	if refreshed != "10.48550/arxiv.1312.6114" {
		t.Errorf("refreshed for %q, want the new DOI", refreshed)
	}
}
