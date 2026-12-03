package rag

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/Jumpst3r/amberglow/backend/db"
)

const addRefOwner = "add-reference@example.com"

func stubReferenceLookup(t *testing.T, facts referenceFacts, err error) *int {
	t.Helper()
	calls := 0
	prevLookup, prevEnrich := lookupReference, enrichReferenceAsync
	lookupReference = func(context.Context, string, bool, bool, bool) (referenceFacts, error) {
		calls++
		return facts, err
	}
	enrichReferenceAsync = func(string, string) {}
	t.Cleanup(func() {
		lookupReference, enrichReferenceAsync = prevLookup, prevEnrich
		db.DB.Exec(`DELETE FROM documents WHERE user_id = $1`, addRefOwner)
		db.DB.Exec(`DELETE FROM collections WHERE owner_id = $1`, addRefOwner)
	})
	return &calls
}

func TestAddReferenceByDOI_CreatesPDFLessRowFromCrossref(t *testing.T) {
	requireCrossrefTestDB(t)
	stubReferenceLookup(t, referenceFacts{
		Title: "Deep learning", Authors: "Yann LeCun, Martin Luther King",
		Year: "2015", Venue: "Nature", CSL: json.RawMessage(lecunRecord),
	}, nil)

	id, err := AddReferenceByDOI(context.Background(), addRefOwner, "Test", "https://doi.org/10.1038/NATURE14539", "Reading/ML")
	if err != nil {
		t.Fatalf("AddReferenceByDOI: %v", err)
	}
	doc, err := db.GetDocument(id)
	if err != nil {
		t.Fatal(err)
	}
	if doc.DOI != "10.1038/nature14539" {
		t.Errorf("doi = %q, want the normalised DOI", doc.DOI)
	}
	if doc.Description != "Deep learning" || doc.Venue != "Nature" || doc.PubYear != "2015" || doc.Volume != "521" {
		t.Errorf("row = title %q venue %q year %q volume %q", doc.Description, doc.Venue, doc.PubYear, doc.Volume)
	}
	if doc.HasPDF == nil || *doc.HasPDF {
		t.Errorf("has_pdf = %v, want false", doc.HasPDF)
	}
	if doc.Collection != "Reading/ML" || len(doc.CollectionIDs) != 1 {
		t.Errorf("collection = %q (ids %v), want it filed under Reading/ML", doc.Collection, doc.CollectionIDs)
	}
	if len(doc.Creators) != 2 || doc.Creators[0].Family != "LeCun" {
		t.Errorf("creators = %+v, want Crossref's names", doc.Creators)
	}
}

func TestAddReferenceByDOI_RefusesADuplicateDOI(t *testing.T) {
	requireCrossrefTestDB(t)
	calls := stubReferenceLookup(t, referenceFacts{Title: "Deep learning"}, nil)

	first, err := AddReferenceByDOI(context.Background(), addRefOwner, "Test", "10.1038/nature14539", "")
	if err != nil {
		t.Fatal(err)
	}
	_, err = AddReferenceByDOI(context.Background(), addRefOwner, "Test", "doi:10.1038/Nature14539", "")
	var dup *DuplicateReferenceError
	if !errors.As(err, &dup) || dup.DocumentID != first {
		t.Fatalf("second add = %v, want a duplicate of %s", err, first)
	}
	if *calls != 1 {
		t.Errorf("looked up %d times, want the duplicate refused before any lookup", *calls)
	}
}

func TestAddReferenceByDOI_UnknownDOI(t *testing.T) {
	requireCrossrefTestDB(t)
	stubReferenceLookup(t, referenceFacts{}, ErrReferenceNotFound)
	if _, err := AddReferenceByDOI(context.Background(), addRefOwner, "Test", "10.9999/nothing", ""); !errors.Is(err, ErrReferenceNotFound) {
		t.Fatalf("err = %v, want ErrReferenceNotFound", err)
	}
	if _, err := AddReferenceByDOI(context.Background(), addRefOwner, "Test", "not a doi", ""); !errors.Is(err, ErrReferenceNotFound) {
		t.Fatalf("err = %v, want ErrReferenceNotFound for a non-DOI", err)
	}
}

func TestAttachDocumentPDF_OnlyOnceAndOnlyOnPDFLessRows(t *testing.T) {
	requireCrossrefTestDB(t)
	stubReferenceLookup(t, referenceFacts{Title: "Attention is all you need"}, nil)
	id, err := AddReferenceByDOI(context.Background(), addRefOwner, "Test", "10.5555/3295222.3295349", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := db.UpdateDocumentFields(id, map[string]string{"pages": "5998-6008"}); err != nil {
		t.Fatal(err)
	}

	ok, err := db.AttachDocumentPDF(id, id+".pdf", "attention.pdf", "abc", 15, 40, 1234, db.IngestTimings{TotalMs: 10, QueueMs: 1, ExtractionMs: 2})
	if err != nil || !ok {
		t.Fatalf("first attach = %v, %v; want it applied", ok, err)
	}
	ok, err = db.AttachDocumentPDF(id, "other.pdf", "other.pdf", "def", 1, 1, 1, db.IngestTimings{TotalMs: 1, QueueMs: 1, ExtractionMs: 1})
	if err != nil || ok {
		t.Fatalf("second attach = %v, %v; want it refused", ok, err)
	}
	doc, err := db.GetDocument(id)
	if err != nil {
		t.Fatal(err)
	}
	if doc.HasPDF == nil || !*doc.HasPDF || doc.PageCount != 15 || doc.ChunkCount != 40 || doc.FileName != "attention.pdf" {
		t.Errorf("after attach: has_pdf %v pages %d chunks %d file %q", doc.HasPDF, doc.PageCount, doc.ChunkCount, doc.FileName)
	}
	if doc.Pages != "5998-6008" || doc.DOI != "10.5555/3295222.3295349" {
		t.Errorf("attach changed metadata: pages %q doi %q", doc.Pages, doc.DOI)
	}
}
