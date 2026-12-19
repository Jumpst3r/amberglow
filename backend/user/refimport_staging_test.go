package user

import (
	"bytes"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/middleware"
)

// stagedFiles lists the reference-import staging directory under tmp. The
// directory is made unlistable on purpose (staging.EnsureDir); the test
// makes it listable again first, which also lets t.TempDir clean it up.
func stagedFiles(t *testing.T, tmp string) []os.DirEntry {
	t.Helper()
	dir := filepath.Join(tmp, "techno-rag-refimport")
	if err := os.Chmod(dir, 0o700); err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		t.Fatal(err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	return entries
}

func postRefImport(t *testing.T, files map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	for field, name := range files {
		w, err := mw.CreateFormFile(field, name)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = w.Write([]byte("@article{a, title={T}}\n"))
	}
	_ = mw.Close()
	gin.SetMode(gin.TestMode)
	g := gin.New()
	g.Use(func(c *gin.Context) { c.Set("user", &middleware.UserClaims{Email: "refimport-staging@example.com"}); c.Next() })
	g.POST("/import-refs", importRefsHandler)
	req := httptest.NewRequest(http.MethodPost, "/import-refs", &buf)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	w := httptest.NewRecorder()
	g.ServeHTTP(w, req)
	return w
}

// A request refused for its PDFs archive leaves nothing staged: the archive
// is checked before the reference file is written anywhere.
func TestRefImportRefusalLeavesNothingStaged(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)
	w := postRefImport(t, map[string]string{"file": "refs.bib", "pdfs": "papers.tar"})
	if w.Code != http.StatusBadRequest {
		t.Fatalf("status %d %s; want 400", w.Code, w.Body)
	}
	entries := stagedFiles(t, tmp)
	if len(entries) != 0 {
		t.Errorf("%d staged files left after a refusal", len(entries))
	}
}

// A queued import keeps what it staged: the worker reads it later.
func TestRefImportQueuedKeepsItsFile(t *testing.T) {
	initStreamTest(t)
	const userID = "refimport-staging@example.com"
	if _, err := db.DB.Exec(`INSERT INTO users (user_id, username, status) VALUES ($1, $1, $2) ON CONFLICT DO NOTHING`, userID, db.UserStatusApproved); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = db.DB.Exec(`DELETE FROM jobs WHERE user_id = $1`, userID)
		_, _ = db.DB.Exec(`DELETE FROM users WHERE user_id = $1`, userID)
	})
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)
	w := postRefImport(t, map[string]string{"file": "refs.bib"})
	if w.Code != http.StatusAccepted {
		t.Fatalf("status %d %s; want 202", w.Code, w.Body)
	}
	entries := stagedFiles(t, tmp)
	if len(entries) != 1 {
		t.Errorf("%d staged files after queueing; want the reference file", len(entries))
	}
}
