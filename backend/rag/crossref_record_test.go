package rag

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"testing"

	"github.com/Jumpst3r/amberglow/backend/db"
)

func requireCrossrefTestDB(t *testing.T) {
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

func fakeCrossref(t *testing.T, raw string, err error) *[]string {
	t.Helper()
	var asked []string
	prev := crossrefLookup
	crossrefLookup = func(_ context.Context, doi string) (json.RawMessage, error) {
		asked = append(asked, doi)
		if raw == "" {
			return nil, err
		}
		return json.RawMessage(raw), err
	}
	t.Cleanup(func() { crossrefLookup = prev })
	// arXiv DOIs go to arXiv's API instead; answer with the same fake so no
	// test reaches the network.
	prevArxiv := arxivLookup
	arxivLookup = func(_ context.Context, id string) (json.RawMessage, error) {
		asked = append(asked, "arxiv:"+id)
		if raw == "" {
			return nil, err
		}
		return json.RawMessage(raw), err
	}
	t.Cleanup(func() { arxivLookup = prevArxiv })
	return &asked
}

const crossrefRecordOwner = "crossref-record@example.com"

func seedCrossrefDoc(t *testing.T, id, pages string, creators []db.Creator) {
	t.Helper()
	if _, err := db.DB.Exec(`
		INSERT INTO documents (id, file_name, description, authors, user_id, user_name, pages)
		VALUES ($1::uuid, 'x.pdf', 'Deep learning', 'Yann Lecun', $2, 'Test', $3)`, id, crossrefRecordOwner, pages); err != nil {
		t.Fatalf("seed: %v", err)
	}
	if len(creators) > 0 {
		if err := db.ReplaceCreators(id, creators); err != nil {
			t.Fatalf("seed creators: %v", err)
		}
	}
	t.Cleanup(func() { db.DB.Exec(`DELETE FROM documents WHERE user_id = $1`, crossrefRecordOwner) })
}

const lecunRecord = `{"type":"article-journal","title":"Deep learning","container-title":"Nature",
	"author":[{"family":"LeCun","given":"Yann"},{"family":"King","given":"Martin Luther","suffix":"Jr."}],
	"issued":{"date-parts":[[2015,5,27]]},"volume":"521","page":"436-444","DOI":"10.1038/nature14539"}`

func TestStoreCrossrefRecord_FillsEmptyFieldsAndParsedNames(t *testing.T) {
	requireCrossrefTestDB(t)
	id := "cccccccc-0000-0000-0000-000000000001"
	seedCrossrefDoc(t, id, "1-2 (kept)", []db.Creator{{Role: db.RoleAuthor, Given: "Yann", Family: "Lecun", Source: db.CreatorSourceParsed}})
	asked := fakeCrossref(t, lecunRecord, nil)

	if !StoreCrossrefRecord(context.Background(), id, "https://doi.org/10.1038/NATURE14539") {
		t.Fatal("StoreCrossrefRecord reported nothing stored")
	}
	if len(*asked) != 1 || (*asked)[0] != "10.1038/nature14539" {
		t.Errorf("asked Crossref for %v, want the bare DOI", *asked)
	}
	doc, err := db.GetDocument(id)
	if err != nil {
		t.Fatal(err)
	}
	if doc.Venue != "Nature" || doc.PubYear != "2015" || doc.Volume != "521" || doc.VenueType != "journal" {
		t.Errorf("filled = venue %q year %q volume %q type %q", doc.Venue, doc.PubYear, doc.Volume, doc.VenueType)
	}
	if doc.Pages != "1-2 (kept)" {
		t.Errorf("pages = %q, want the existing value kept", doc.Pages)
	}
	if doc.RawCSL == "" {
		t.Error("raw_csl not stored")
	}
	if len(doc.Creators) != 2 || doc.Creators[0].Family != "LeCun" || doc.Creators[1].Family != "King, Jr." ||
		doc.Creators[0].Source != db.CreatorSourceCrossref {
		t.Errorf("creators = %+v, want Crossref's names replacing the parse", doc.Creators)
	}
}

func TestStoreCrossrefRecord_KeepsBetterNamesAndRecordsMisses(t *testing.T) {
	requireCrossrefTestDB(t)
	id := "cccccccc-0000-0000-0000-000000000002"
	seedCrossrefDoc(t, id, "", []db.Creator{{Role: db.RoleAuthor, Given: "Yann", Family: "LeCun", Source: db.CreatorSourceDblp}})
	fakeCrossref(t, lecunRecord, nil)
	StoreCrossrefRecord(context.Background(), id, "10.1038/nature14539")
	if doc, _ := db.GetDocument(id); len(doc.Creators) != 1 || doc.Creators[0].Source != db.CreatorSourceDblp {
		t.Errorf("creators = %+v, want DBLP's kept", doc.Creators)
	}

	// Not found: recorded, so it is not looked up again.
	missID := "cccccccc-0000-0000-0000-000000000003"
	seedCrossrefDoc(t, missID, "", nil)
	asked := fakeCrossref(t, "", nil)
	if StoreCrossrefRecord(context.Background(), missID, "10.48550/arXiv.2106.09685") {
		t.Error("a miss reported a stored record")
	}
	// An arXiv DOI is DataCite's: it is looked up on arXiv, not Crossref.
	if len(*asked) != 1 || (*asked)[0] != "arxiv:2106.09685" {
		t.Errorf("lookups = %v, want only arXiv's", *asked)
	}
	if doc, _ := db.GetDocument(missID); doc.RawCSL != "{}" {
		t.Errorf("raw_csl after a miss = %q, want {}", doc.RawCSL)
	}

	// A transient failure leaves the cache empty for a retry.
	failID := "cccccccc-0000-0000-0000-000000000004"
	seedCrossrefDoc(t, failID, "", nil)
	fakeCrossref(t, "", errors.New("503"))
	StoreCrossrefRecord(context.Background(), failID, "10.1038/nature14539")
	if doc, _ := db.GetDocument(failID); doc.RawCSL != "" {
		t.Errorf("raw_csl after an error = %q, want it empty", doc.RawCSL)
	}
}

// The Crossref record of 10.1109/SP.2010.32 corrects a year read off the
// pages (the IEEE Xplore download stamp's), which it used to fill around.
const bootstrappingRecord = `{"type":"paper-conference","title":"Bootstrapping Trust in Commodity Computers",
	"container-title":"2010 IEEE Symposium on Security and Privacy",
	"author":[{"family":"Parno","given":"Bryan"},{"family":"McCune","given":"Jonathan M."},{"family":"Perrig","given":"Adrian"}],
	"issued":{"date-parts":[[2010]]},"DOI":"10.1109/SP.2010.32"}`

func TestStoreCrossrefRecord_ReplacesAYearReadOffThePages(t *testing.T) {
	requireCrossrefTestDB(t)
	id := "cccccccc-0000-0000-0000-000000000005"
	seedCrossrefDoc(t, id, "", nil)
	if _, err := db.DB.Exec(`UPDATE documents SET pub_year = '2026', pub_date = '2026-12-10' WHERE id = $1`, id); err != nil {
		t.Fatal(err)
	}
	if err := db.MarkFieldSources(id, []string{"pub_date", "pub_year"}, db.FieldSourcePDF); err != nil {
		t.Fatal(err)
	}
	fakeCrossref(t, bootstrappingRecord, nil)
	StoreCrossrefRecord(context.Background(), id, "10.1109/SP.2010.32")
	doc, err := db.GetDocument(id)
	if err != nil {
		t.Fatal(err)
	}
	if doc.PubYear != "2010" || doc.PubDate != "2010" || doc.Venue != "2010 IEEE Symposium on Security and Privacy" {
		t.Errorf("year %q date %q venue %q; want the record's", doc.PubYear, doc.PubDate, doc.Venue)
	}
	if doc.FieldSources["pub_year"] != db.FieldSourceCrossref {
		t.Errorf("sources = %v; want the year marked as Crossref's", doc.FieldSources)
	}

	// The owner's year stays, whatever the record says.
	userID := "cccccccc-0000-0000-0000-000000000006"
	seedCrossrefDoc(t, userID, "", nil)
	if _, err := db.DB.Exec(`UPDATE documents SET pub_year = '2009' WHERE id = $1`, userID); err != nil {
		t.Fatal(err)
	}
	if err := db.MarkFieldSources(userID, []string{"pub_year"}, db.FieldSourceUser); err != nil {
		t.Fatal(err)
	}
	StoreCrossrefRecord(context.Background(), userID, "10.1109/SP.2010.32")
	if doc, _ := db.GetDocument(userID); doc.PubYear != "2009" {
		t.Errorf("owner's year replaced: %q", doc.PubYear)
	}
}
