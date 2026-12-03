package admin

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/Jumpst3r/amberglow/backend/db"
)

func TestSetDocumentLicense(t *testing.T) {
	requireTestDB(t)
	const (
		owner = "license-admin@example.com"
		docID = "1c0e0003-0003-4000-8000-000000000001"
	)
	cleanup := func() { db.DB.Exec(`DELETE FROM documents WHERE user_id = $1`, owner) }
	cleanup()
	t.Cleanup(cleanup)
	if _, err := db.DB.Exec(`INSERT INTO documents (id, file_name, user_id, user_name) VALUES ($1, 'p.pdf', $2, 'O')`, docID, owner); err != nil {
		t.Fatal(err)
	}
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.PUT("/documents/:id/license", setDocumentLicenseHandler)
	put := func(id, body string) (int, map[string]any) {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPut, "/documents/"+id+"/license", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		r.ServeHTTP(w, req)
		var out map[string]any
		_ = json.Unmarshal(w.Body.Bytes(), &out)
		return w.Code, out
	}

	if code, out := put(docID, `{"license":"https://creativecommons.org/licenses/by/4.0/"}`); code != 200 || out["license"] != "cc-by" || out["license_permissive"] != true {
		t.Errorf("CC BY URL: %d %v", code, out)
	}
	doc, err := db.GetDocument(docID)
	if err != nil || doc.License != "cc-by" || doc.LicenseSource != "admin" || doc.LicenseURL != "https://creativecommons.org/licenses/by/4.0/" {
		t.Errorf("stored: %+v %v", doc, err)
	}
	if code, out := put(docID, `{"license":"arxiv-nonexclusive"}`); code != 200 || out["license_permissive"] != false {
		t.Errorf("canonical id: %d %v", code, out)
	}
	if code, _ := put(docID, `{"license":"banana"}`); code != http.StatusBadRequest {
		t.Errorf("unknown licence: %d", code)
	}
	if code, _ := put("1c0e0003-0003-4000-8000-0000000000ff", `{"license":"cc-by"}`); code != http.StatusNotFound {
		t.Errorf("unknown document: %d", code)
	}
}
