package user

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/middleware"
)

const (
	autofileReader = "autofile-reader@example.com"
	autofileOwner  = "autofile-share-owner@example.com"
)

func autofileRouter(userID string) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	g := r.Group("/api/user")
	g.Use(func(c *gin.Context) {
		c.Set("user", &middleware.UserClaims{Email: userID, Name: "Reader"})
		c.Next()
	})
	g.GET("/documents/:id/autofile", getDocumentAutofileHandler)
	g.POST("/documents/:id/autofile/accept", acceptDocumentAutofileHandler)
	g.POST("/documents/:id/autofile/undo", undoDocumentAutofileHandler)
	g.PUT("/preferences/auto-file", putAutoFileModeHandler)
	return r
}

func TestAutofileSharedSuggestionNeedsAcknowledgement(t *testing.T) {
	requireTestDB(t)
	cleanup := func() {
		db.DB.Exec(`DELETE FROM documents WHERE user_id IN ($1, $2)`, autofileReader, autofileOwner)
		db.DB.Exec(`DELETE FROM collections WHERE owner_id IN ($1, $2)`, autofileReader, autofileOwner)
		db.DB.Exec(`DELETE FROM user_preferences WHERE user_id = $1`, autofileReader)
	}
	cleanup()
	t.Cleanup(cleanup)

	shared, err := db.CreateCollection(autofileOwner, "Lab reading")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.DB.Exec(`INSERT INTO collection_members (collection_id, user_id, permission) VALUES ($1, $2, 'write')`,
		shared.ID, autofileReader); err != nil {
		t.Fatal(err)
	}
	doc := seedBulkDoc(t, autofileReader, "ColBERT", "2020")
	if err := db.UpsertDocumentAutofile(db.DocumentAutofile{
		DocumentID: doc, CollectionID: shared.ID, Confidence: "high", Shared: true,
		Status: db.AutoFileStatusSuggested, Route: "extension",
	}); err != nil {
		t.Fatal(err)
	}

	r := autofileRouter(autofileReader)

	w := postJSON(r, http.MethodGet, "/api/user/documents/"+doc+"/autofile", nil)
	var got struct {
		Autofile *documentAutofileJSON `json:"autofile"`
	}
	json.Unmarshal(w.Body.Bytes(), &got)
	if w.Code != http.StatusOK || got.Autofile == nil || !got.Autofile.Shared || got.Autofile.Status != "suggested" {
		t.Fatalf("get: %d %s", w.Code, w.Body.String())
	}

	// Without the acknowledgement, nothing moves.
	w = postJSON(r, http.MethodPost, "/api/user/documents/"+doc+"/autofile/accept", map[string]any{})
	if w.Code != http.StatusPreconditionRequired {
		t.Fatalf("accept without ack: %d %s", w.Code, w.Body.String())
	}
	if id, _ := db.DocumentPrimaryCollectionID(doc); id == shared.ID {
		t.Fatal("filed into a shared collection without acknowledgement")
	}

	// A stranger cannot act on someone else's paper.
	w = postJSON(autofileRouter(autofileOwner), http.MethodPost, "/api/user/documents/"+doc+"/autofile/accept",
		map[string]any{"acknowledge_shared": true})
	if w.Code != http.StatusForbidden {
		t.Fatalf("stranger accept: %d", w.Code)
	}

	w = postJSON(r, http.MethodPost, "/api/user/documents/"+doc+"/autofile/accept", map[string]any{"acknowledge_shared": true})
	if w.Code != http.StatusOK {
		t.Fatalf("accept with ack: %d %s", w.Code, w.Body.String())
	}
	d, _ := db.GetDocument(doc)
	if id, _ := db.DocumentPrimaryCollectionID(doc); id != shared.ID || d.Collection != "" {
		t.Fatalf("after accept: collection_id=%v collection=%q", id, d.Collection)
	}
	if rec, _ := db.GetDocumentAutofile(doc); rec.Status != db.AutoFileStatusAccepted {
		t.Fatalf("status = %q", rec.Status)
	}
	// Accepted means there is nothing left to offer.
	w = postJSON(r, http.MethodPost, "/api/user/documents/"+doc+"/autofile/accept", map[string]any{"acknowledge_shared": true})
	if w.Code != http.StatusConflict {
		t.Fatalf("second accept: %d", w.Code)
	}
}

func TestAutofileUndo(t *testing.T) {
	requireTestDB(t)
	cleanup := func() {
		db.DB.Exec(`DELETE FROM documents WHERE user_id = $1`, autofileReader)
		db.DB.Exec(`DELETE FROM collections WHERE owner_id = $1`, autofileReader)
	}
	cleanup()
	t.Cleanup(cleanup)

	col, err := db.CreateCollection(autofileReader, "Retrieval")
	if err != nil {
		t.Fatal(err)
	}
	doc := seedBulkDoc(t, autofileReader, "SPLADE", "2021")
	db.UpdateDocumentFields(doc, map[string]string{"collection": "Retrieval"})
	db.SyncDocumentCollectionID(doc, col.ID)
	db.UpsertDocumentAutofile(db.DocumentAutofile{
		DocumentID: doc, CollectionID: col.ID, Confidence: "high", Status: db.AutoFileStatusFiled, Route: "mcp",
	})

	r := autofileRouter(autofileReader)
	w := postJSON(r, http.MethodPost, "/api/user/documents/"+doc+"/autofile/undo", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("undo: %d %s", w.Code, w.Body.String())
	}
	d, _ := db.GetDocument(doc)
	if id, _ := db.DocumentPrimaryCollectionID(doc); d.Collection != "" || id != "" {
		t.Fatalf("after undo: %q %v", d.Collection, id)
	}
	if rec, _ := db.GetDocumentAutofile(doc); rec.Status != db.AutoFileStatusReverted {
		t.Fatalf("status = %q", rec.Status)
	}

	w = postJSON(r, http.MethodPut, "/api/user/preferences/auto-file", map[string]string{"mode": "always"})
	if w.Code != http.StatusBadRequest {
		t.Fatalf("bad mode accepted: %d", w.Code)
	}
}
