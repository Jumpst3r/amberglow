package user

import (
	"bytes"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/jobs"
	"github.com/Jumpst3r/amberglow/backend/middleware"
	"github.com/Jumpst3r/amberglow/backend/rag"
)

func postWebPage(t *testing.T, user, url, title string) (int, map[string]any) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(func(c *gin.Context) { c.Set("user", &middleware.UserClaims{Email: user}); c.Next() })
	r.POST("/api/user/extension-import", extensionImportHandler)

	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	fw, _ := mw.CreateFormFile("file", "page.html")
	_, _ = fw.Write([]byte("<html><body><p>Hello</p></body></html>"))
	_ = mw.WriteField("kind", "web_page")
	_ = mw.WriteField("source_url", url)
	_ = mw.WriteField("description", title)
	_ = mw.WriteField("site", "Example Site")
	_ = mw.WriteField("published", "2015-04-08T10:00:00+02:00")
	_ = mw.Close()
	req := httptest.NewRequest(http.MethodPost, "/api/user/extension-import", &body)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	var out map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	return w.Code, out
}

// A page saved from the extension is queued as a web page; a page already
// added by its address without a copy gets this one; a page that has one is a
// duplicate.
func TestExtensionImportWebPage(t *testing.T) {
	requireTestDB(t)
	streamTestInit.Do(func() {
		os.Setenv("POSTGRES_URL", os.Getenv("TEST_POSTGRES_URL"))
		if jobs.R == nil {
			jobs.Init()
		}
	})
	const user = "ext-webpage@example.com"
	t.Cleanup(func() {
		_, _ = db.DB.Exec(`DELETE FROM documents WHERE user_id = $1`, user)
		_, _ = db.DB.Exec(`DELETE FROM pdf_work_queue WHERE job_id IN (SELECT id FROM jobs WHERE user_id = $1)`, user)
		// Queued jobs left behind would read as a stalled queue to other tests.
		_, _ = db.DB.Exec(`DELETE FROM jobs WHERE user_id = $1`, user)
	})

	code, out := postWebPage(t, user, "https://example.org/new-page", "New page")
	if code != http.StatusAccepted || out["job_id"] == nil {
		t.Fatalf("new page: %d %v", code, out)
	}
	job, err := db.GetJobByID(out["job_id"].(string))
	if err != nil || job == nil {
		t.Fatalf("job: %v", err)
	}
	for k, want := range map[string]any{"web_capture": true, "item_type": "webpage", "venue": "Example Site", "pub_date": "2015-04-08", "is_research_paper": false, "description": "New page"} {
		if job.Extra[k] != want {
			t.Errorf("job extra %s = %v, want %v", k, job.Extra[k], want)
		}
	}

	// Added by its address first, then captured: the capture attaches.
	id, err := rag.AddWebPage(t.Context(), user, "U", "https://example.org/saved", "Saved", "")
	if err != nil {
		t.Fatal(err)
	}
	code, out = postWebPage(t, user, "https://example.org/saved", "Saved")
	if code != http.StatusAccepted || out["doc_id"] != id {
		t.Fatalf("attach: %d %v, want doc %s", code, out, id)
	}
	if job, _ := db.GetJobByID(out["job_id"].(string)); job == nil || job.Extra["attach_existing"] != true {
		t.Errorf("attach job extra = %v", job)
	}

	// A page that already has its copy is a duplicate.
	if _, err := db.DB.Exec(`UPDATE documents SET pdf_blob_name = 'x.pdf' WHERE id = $1`, id); err != nil {
		t.Fatal(err)
	}
	code, out = postWebPage(t, user, "https://example.org/saved", "Saved")
	if code != http.StatusOK || out["duplicate"] != true || out["doc_id"] != id {
		t.Errorf("duplicate: %d %v", code, out)
	}
}
