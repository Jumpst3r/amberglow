package user

import (
	"net/http"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/middleware"
)

const (
	rlOwner    = "read-later-acl-owner@example.com"
	rlReader   = "read-later-acl-reader@example.com"
	rlStranger = "read-later-acl-stranger@example.com"
)

// A shared paper's read-later flag follows the document access rules every
// route uses: a share on any collection the paper is filed in counts, not
// only its primary one, and a trashed paper is out of reach.
func TestSharedReadLaterFollowsDocumentAccess(t *testing.T) {
	requireTestDB(t)
	cleanup := func() {
		db.DB.Exec(`DELETE FROM documents WHERE user_id = $1`, rlOwner)
		db.DB.Exec(`DELETE FROM collections WHERE owner_id = $1`, rlOwner)
	}
	cleanup()
	t.Cleanup(cleanup)

	var primary, shared string
	for name, dst := range map[string]*string{"Primary": &primary, "Shared": &shared} {
		if err := db.DB.QueryRow(`INSERT INTO collections (owner_id, name) VALUES ($1, $2) RETURNING id`, rlOwner, name).Scan(dst); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.DB.Exec(`INSERT INTO collection_members (collection_id, user_id, permission) VALUES ($1, $2, 'read')`, shared, rlReader); err != nil {
		t.Fatal(err)
	}
	docID := seedBulkDoc(t, rlOwner, "Filed twice", "2020")
	if _, err := db.DB.Exec(`UPDATE documents SET collection_id = $2 WHERE id = $1`, docID, primary); err != nil {
		t.Fatal(err)
	}
	if _, err := db.DB.Exec(`INSERT INTO document_collections (document_id, collection_id) VALUES ($1, $2), ($1, $3)`, docID, primary, shared); err != nil {
		t.Fatal(err)
	}

	router := func(userID string) *gin.Engine {
		gin.SetMode(gin.TestMode)
		r := gin.New()
		g := r.Group("/api/user")
		g.Use(func(c *gin.Context) {
			c.Set("user", &middleware.UserClaims{Email: userID})
			c.Next()
		})
		g.PUT("/documents/:id/read-later", setReadLaterHandler)
		return r
	}
	put := func(userID string) int {
		return postJSON(router(userID), http.MethodPut, "/api/user/documents/"+docID+"/read-later", map[string]any{"read_later": true}).Code
	}

	if got := put(rlReader); got != http.StatusOK {
		t.Errorf("reader through the secondary collection: %d, want 200", got)
	}
	if got := put(rlStranger); got != http.StatusNotFound {
		t.Errorf("stranger: %d, want 404", got)
	}
	if _, err := db.DB.Exec(`UPDATE documents SET deleted_at = NOW() WHERE id = $1`, docID); err != nil {
		t.Fatal(err)
	}
	if got := put(rlReader); got != http.StatusNotFound {
		t.Errorf("reader on a trashed paper: %d, want 404", got)
	}
}
