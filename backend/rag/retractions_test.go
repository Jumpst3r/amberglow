package rag

import (
	"context"
	"errors"
	"testing"

	"github.com/Jumpst3r/amberglow/backend/crossref"
	"github.com/Jumpst3r/amberglow/backend/db"
)

const rtOwner = "retraction-pass@example.com"

func seedDOIPaper(t *testing.T, id, doi string) {
	t.Helper()
	if _, err := db.DB.Exec(`
		INSERT INTO documents (id, file_name, description, authors, user_id, user_name, is_research_paper, venue, pub_year, doi)
		VALUES ($1::uuid, 'x.pdf', 'A Paper That May Be Retracted', 'A. Author', $2, 'Test', TRUE, 'Journal', '2020', $3)`,
		id, rtOwner, doi); err != nil {
		t.Fatalf("seed: %v", err)
	}
}

func retractionNotifications(t *testing.T) int {
	t.Helper()
	var n int
	if err := db.DB.QueryRow(`SELECT COUNT(*) FROM user_notifications WHERE user_id = $1 AND kind = $2`,
		rtOwner, db.NotifyPaperRetracted).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestRetractionPass(t *testing.T) {
	requireCrossrefTestDB(t)
	clean := func() {
		db.DB.Exec(`DELETE FROM user_notifications WHERE user_id = $1`, rtOwner)
		db.DB.Exec(`DELETE FROM documents WHERE user_id = $1`, rtOwner)
	}
	clean()
	t.Cleanup(clean)

	answers := map[string][]crossref.Update{
		"10.1000/retracted": {
			{Type: crossref.UpdateExpressionOfConcern, NoticeDOI: "10.1000/eoc", Date: "2020-05"},
			{Type: crossref.UpdateRetraction, NoticeDOI: "10.1000/notice", Date: "2020-06-04", Source: "retraction-watch"},
		},
	}
	var asked []string
	prev := lookupWorkUpdates
	lookupWorkUpdates = func(_ context.Context, doi string) ([]crossref.Update, error) {
		asked = append(asked, doi)
		if doi == "10.1000/flaky" {
			return nil, errors.New("crossref down")
		}
		return answers[doi], nil
	}
	t.Cleanup(func() { lookupWorkUpdates = prev })

	retracted := "dddddddd-0000-0000-0000-0000000000a1"
	clean1 := "dddddddd-0000-0000-0000-0000000000a2"
	arxiv := "dddddddd-0000-0000-0000-0000000000a3"
	flaky := "dddddddd-0000-0000-0000-0000000000a4"
	seedDOIPaper(t, retracted, "10.1000/RETRACTED")
	seedDOIPaper(t, clean1, "10.1000/fine")
	seedDOIPaper(t, arxiv, "10.48550/arXiv.2301.00001")
	seedDOIPaper(t, flaky, "10.1000/flaky")
	// The flaky paper had a notice recorded by an earlier pass.
	if err := db.SetRetraction(flaky, &db.Retraction{Status: crossref.UpdateWithdrawal}); err != nil {
		t.Fatal(err)
	}
	db.DB.Exec(`UPDATE documents SET retraction_checked_doi = '10.1000/flaky' WHERE id = $1`, flaky)

	CheckRetractions()

	for _, d := range asked {
		if d == "10.48550/arxiv.2301.00001" {
			t.Error("an arXiv DOI was asked of Crossref")
		}
	}
	r, err := db.GetRetraction(retracted)
	if err != nil || r == nil {
		t.Fatalf("retraction = %v, %v", r, err)
	}
	if r.Status != crossref.UpdateRetraction || r.NoticeDOI != "10.1000/notice" || r.Date != "2020-06-04" {
		t.Errorf("retraction = %+v, want the 2020 retraction", r)
	}
	if r, _ := db.GetRetraction(clean1); r != nil {
		t.Errorf("clean paper carries %+v", r)
	}
	if r, _ := db.GetRetraction(flaky); r == nil || r.Status != crossref.UpdateWithdrawal {
		t.Errorf("a failed lookup changed the notice on record: %+v", r)
	}
	if n := retractionNotifications(t); n != 1 {
		t.Errorf("%d notifications, want 1 for the retracted paper", n)
	}

	// Checked papers are not claimed again inside the interval.
	again, err := db.ClaimDocumentsForRetractionCheck(1000, retractionInterval)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range again {
		if c.ID == retracted || c.ID == clean1 {
			t.Errorf("%s was claimed twice within a week", c.ID)
		}
	}

	// Finding the same notice again does not notify twice.
	recordRetraction(db.RetractionCandidate{ID: retracted, UserID: rtOwner, Status: crossref.UpdateRetraction},
		&answers["10.1000/retracted"][1])
	if r, _ := db.GetRetraction(retracted); r == nil || r.Status != crossref.UpdateRetraction {
		t.Errorf("after re-finding the same notice: %+v", r)
	}
	if n := retractionNotifications(t); n != 1 {
		t.Errorf("%d notifications after re-finding the same notice, want 1", n)
	}

	// A corrected DOI hides the old notice and puts the paper first in line.
	if err := db.SetDocumentDOI(retracted, "10.1000/fine"); err != nil {
		t.Fatal(err)
	}
	if r, _ := db.GetRetraction(retracted); r != nil {
		t.Errorf("notice for the old DOI still shown after the DOI changed: %+v", r)
	}
	next, err := db.ClaimDocumentsForRetractionCheck(1, retractionInterval)
	if err != nil || len(next) != 1 || next[0].ID != retracted {
		t.Errorf("after a DOI change claimed %+v, %v; want the paper rechecked first", next, err)
	}
}
