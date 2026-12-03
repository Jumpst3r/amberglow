package db

import "testing"

func TestFillDocumentWorkKeepsWhatIsThere(t *testing.T) {
	requireTestDB(t)
	const user = "fill-work-user"
	const blank = "bbbbbbbb-0000-0000-0000-000000000001"
	const set = "bbbbbbbb-0000-0000-0000-000000000002"
	t.Cleanup(func() { _, _ = DB.Exec(`DELETE FROM documents WHERE user_id = $1`, user) })
	if _, err := DB.Exec(`INSERT INTO documents (id, file_name, description, user_id, user_name) VALUES ($1, 'a.pdf', 'A', $2, 'T')`, blank, user); err != nil {
		t.Fatal(err)
	}
	if _, err := DB.Exec(`INSERT INTO documents (id, file_name, description, user_id, user_name, item_type, publisher, pub_year)
		VALUES ($1, 'b.pdf', 'B', $2, 'T', 'book', 'Owner Press', '1999')`, set, user); err != nil {
		t.Fatal(err)
	}

	untyped, err := UntypedDocuments("bbbbbbbb-0000-0000-0000-000000000000", 10)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, d := range untyped {
		if d.ID == set {
			t.Error("a typed row was listed as untyped")
		}
		found = found || d.ID == blank
	}
	if !found {
		t.Error("the untyped row was not listed")
	}

	for _, id := range []string{blank, set} {
		if err := FillDocumentWork(id, "standard", "IETF", "RFC 9110", "2022-06", "2022"); err != nil {
			t.Fatal(err)
		}
	}
	a, _ := GetDocument(blank)
	if a.ItemType != "standard" || a.Publisher != "IETF" || a.Number != "RFC 9110" || a.PubDate != "2022-06" || a.PubYear != "2022" {
		t.Errorf("blank row: %+v", a)
	}
	b, _ := GetDocument(set)
	if b.ItemType != "book" || b.Publisher != "Owner Press" || b.PubYear != "1999" || b.PubDate != "" || b.Number != "RFC 9110" {
		t.Errorf("set row: type %q publisher %q year %q date %q number %q", b.ItemType, b.Publisher, b.PubYear, b.PubDate, b.Number)
	}
}

func TestUpdateDocumentWorkFields(t *testing.T) {
	requireTestDB(t)
	const user = "work-fields-user"
	const id = "cccccccc-0000-0000-0000-000000000001"
	t.Cleanup(func() { _, _ = DB.Exec(`DELETE FROM documents WHERE user_id = $1`, user) })
	if _, err := DB.Exec(`INSERT INTO documents (id, file_name, description, user_id, user_name) VALUES ($1, 'a.pdf', 'A', $2, 'T')`, id, user); err != nil {
		t.Fatal(err)
	}
	if _, bad := NormalizeWorkFields(map[string]string{"title": "x"}); bad != "title" {
		t.Errorf("an unknown key was accepted")
	}
	patch, bad := NormalizeWorkFields(map[string]string{"ISBN": " 978-1 ", "edition": "2nd"})
	if bad != "" {
		t.Fatal(bad)
	}
	if err := UpdateDocumentWorkFields(id, patch); err != nil {
		t.Fatal(err)
	}
	patch, _ = NormalizeWorkFields(map[string]string{"edition": "", "genre": "Technical report"})
	if err := UpdateDocumentWorkFields(id, patch); err != nil {
		t.Fatal(err)
	}
	d, err := GetDocument(id)
	if err != nil {
		t.Fatal(err)
	}
	if len(d.WorkFields) != 2 || d.WorkFields["ISBN"] != "978-1" || d.WorkFields["genre"] != "Technical report" {
		t.Errorf("work fields = %v", d.WorkFields)
	}
	docs, err := ListDocumentsByUserID(user)
	if err != nil || len(docs) != 1 || docs[0].WorkFields["ISBN"] != "978-1" {
		t.Errorf("list: %v %+v", err, docs)
	}
}

func TestWorkInferenceAndFillWorkFields(t *testing.T) {
	requireTestDB(t)
	const user = "work-inference-user"
	const id = "eeeeeeee-0000-0000-0000-000000000001"
	t.Cleanup(func() { _, _ = DB.Exec(`DELETE FROM documents WHERE user_id = $1`, user) })
	if _, err := DB.Exec(`INSERT INTO documents (id, file_name, description, user_id, user_name, csl_fields)
		VALUES ($1, 'a.pdf', 'A', $2, 'T', '{"genre": "Owner genre"}')`, id, user); err != nil {
		t.Fatal(err)
	}
	if err := SetDocumentWorkInference(id, WorkInferenceFailed); err != nil {
		t.Fatal(err)
	}
	var inference string
	var at *string
	if err := DB.QueryRow(`SELECT work_inference, work_inferred_at::text FROM documents WHERE id = $1`, id).Scan(&inference, &at); err != nil {
		t.Fatal(err)
	}
	if inference != WorkInferenceFailed || at == nil {
		t.Errorf("work_inference = %q at %v", inference, at)
	}

	if err := FillDocumentWorkFields(id, map[string]string{"genre": "Datasheet", "ISBN": "9780262035613", "title": "x", "edition": ""}); err != nil {
		t.Fatal(err)
	}
	d, err := GetDocument(id)
	if err != nil {
		t.Fatal(err)
	}
	if d.WorkFields["genre"] != "Owner genre" || d.WorkFields["ISBN"] != "9780262035613" || len(d.WorkFields) != 2 {
		t.Errorf("work fields = %v", d.WorkFields)
	}
	if !ValidWorkInference(WorkInferenceNoText) || ValidWorkInference("bogus") || ValidWorkInference("") {
		t.Error("ValidWorkInference")
	}
}
