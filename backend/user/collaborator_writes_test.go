package user

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/middleware"
)

const (
	collabOwner  = "collab-writes-owner@example.com"
	collabReader = "collab-writes-reader@example.com"
	collabWriter = "collab-writes-writer@example.com"
	collabDoc    = "c011ab00-0000-4000-8000-000000000001"
)

// seedCollabFixture files one of collabOwner's papers (no DOI, no summary)
// in a collection shared read-only with collabReader and with write access
// with collabWriter.
func seedCollabFixture(t *testing.T) {
	t.Helper()
	cleanup := func() {
		db.DB.Exec(`DELETE FROM documents WHERE id = $1`, collabDoc)
		db.DB.Exec(`DELETE FROM collections WHERE owner_id = $1`, collabOwner)
		db.DB.Exec(`DELETE FROM user_preferences WHERE user_id IN ($1, $2, $3)`, collabOwner, collabReader, collabWriter)
	}
	cleanup()
	t.Cleanup(cleanup)
	var col string
	if err := db.DB.QueryRow(`INSERT INTO collections (owner_id, name) VALUES ($1, 'Collab') RETURNING id`, collabOwner).Scan(&col); err != nil {
		t.Fatal(err)
	}
	if _, err := db.DB.Exec(`
		INSERT INTO documents (id, file_name, description, user_id, user_name, collection, collection_id)
		VALUES ($1, 'c.pdf', 'Collab paper', $2, 'O', 'Collab', $3)`, collabDoc, collabOwner, col); err != nil {
		t.Fatal(err)
	}
	if _, err := db.DB.Exec(`INSERT INTO document_collections (document_id, collection_id) VALUES ($1, $2)`, collabDoc, col); err != nil {
		t.Fatal(err)
	}
	if _, err := db.DB.Exec(`
		INSERT INTO collection_members (collection_id, user_id, permission)
		VALUES ($1, $2, 'read'), ($1, $3, 'write')`, col, collabReader, collabWriter); err != nil {
		t.Fatal(err)
	}
}

func collabRouter(user string, route string, h gin.HandlerFunc) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(func(c *gin.Context) { c.Set("user", &middleware.UserClaims{Email: user}); c.Next() })
	r.POST(route, h)
	r.GET(route, h)
	return r
}

// A read-only collaborator gets a summary of a shared paper, billed to them,
// but it is not stored on the owner's paper; the owner's is.
func TestDocumentSummaryStoredOnlyByAnEditor(t *testing.T) {
	requireTestDB(t)
	seedCollabFixture(t)

	var asked []string
	prev := generateDocumentSummary
	generateDocumentSummary = func(_ context.Context, docID, userID string) (string, error) {
		asked = append(asked, userID)
		return "summary for " + userID, nil
	}
	t.Cleanup(func() { generateDocumentSummary = prev })

	get := func(user string) (int, string) {
		w := httptest.NewRecorder()
		collabRouter(user, "/documents/:id/summary", documentSummaryHandler).
			ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/documents/"+collabDoc+"/summary", nil))
		var body struct {
			Summary string `json:"summary"`
		}
		_ = json.Unmarshal(w.Body.Bytes(), &body)
		return w.Code, body.Summary
	}

	if code, got := get(collabReader); code != http.StatusOK || got != "summary for "+collabReader {
		t.Fatalf("reader: %d %q", code, got)
	}
	if stored, _ := db.GetDocumentSummary(collabDoc); stored != "" {
		t.Fatalf("a read-only collaborator's summary was stored on the owner's paper: %q", stored)
	}

	if code, got := get(collabWriter); code != http.StatusOK || got != "summary for "+collabWriter {
		t.Fatalf("writer: %d %q", code, got)
	}
	if stored, _ := db.GetDocumentSummary(collabDoc); stored != "summary for "+collabWriter {
		t.Fatalf("stored after a writer's request = %q", stored)
	}
	// Stored now: nobody generates it again.
	if code, got := get(collabReader); code != http.StatusOK || got != "summary for "+collabWriter {
		t.Fatalf("reader after storing: %d %q", code, got)
	}
	if len(asked) != 2 || asked[0] != collabReader || asked[1] != collabWriter {
		t.Errorf("generated for %v", asked)
	}
}

// Refetching citation data rewrites the paper, so a read-only collaborator
// may not.
func TestRefetchMetadataNeedsWriteAccess(t *testing.T) {
	requireTestDB(t)
	seedCollabFixture(t)

	post := func(user string) int {
		w := httptest.NewRecorder()
		collabRouter(user, "/documents/:id/refetch-metadata", refetchMetadataHandler).
			ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/documents/"+collabDoc+"/refetch-metadata", nil))
		return w.Code
	}
	if code := post(collabReader); code != http.StatusForbidden {
		t.Errorf("reader: %d, want 403", code)
	}
	if code := post("collab-writes-stranger@example.com"); code != http.StatusNotFound {
		t.Errorf("stranger: %d, want 404", code)
	}
	// The paper has no DOI, so an editor's refetch ends before any upstream call.
	for _, u := range []string{collabWriter, collabOwner} {
		if code := post(u); code != http.StatusOK {
			t.Errorf("%s: %d, want 200", u, code)
		}
	}
}

// The owner's opt-outs apply to a refetch of their paper whoever asks.
func TestCitationSourcesAllowedHonoursEveryAccount(t *testing.T) {
	requireTestDB(t)
	seedCollabFixture(t)

	if oc, oa := citationSourcesAllowed(collabOwner, collabWriter); !oc || !oa {
		t.Fatalf("no opt-outs: oc=%v oa=%v", oc, oa)
	}
	if err := db.SetIntegrationPrefs(collabOwner, &db.IntegrationPrefs{DisableOpenAlex: true}); err != nil {
		t.Fatal(err)
	}
	if oc, oa := citationSourcesAllowed(collabOwner, collabWriter); !oc || oa {
		t.Errorf("owner turned OpenAlex off: oc=%v oa=%v", oc, oa)
	}
	if err := db.SetIntegrationPrefs(collabWriter, &db.IntegrationPrefs{DisableOpenCitations: true}); err != nil {
		t.Fatal(err)
	}
	if oc, oa := citationSourcesAllowed(collabOwner, collabWriter); oc || oa {
		t.Errorf("both turned off: oc=%v oa=%v", oc, oa)
	}
}
