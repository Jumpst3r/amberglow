package user

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/middleware"
)

const (
	rejoinOwner  = "share-rejoin-owner@example.com"
	rejoinMember = "share-rejoin-member@example.com"
)

func shareRouter(user string) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(func(c *gin.Context) { c.Set("user", &middleware.UserClaims{Email: user}); c.Next() })
	r.POST("/share/accept", acceptShareHandler)
	r.DELETE("/collections/:name/members/:uid", removeMemberHandler)
	return r
}

func acceptLink(t *testing.T, user, token string) int {
	t.Helper()
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/share/accept", strings.NewReader(`{"token":"`+token+`"}`))
	req.Header.Set("Content-Type", "application/json")
	shareRouter(user).ServeHTTP(w, req)
	return w.Code
}

func isMember(t *testing.T, collectionID, user string) bool {
	t.Helper()
	var n int
	if err := db.DB.QueryRow(`SELECT COUNT(*) FROM collection_members WHERE collection_id = $1 AND user_id = $2`, collectionID, user).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n > 0
}

// A member the owner removed cannot come straight back with the link they
// joined through; a link the owner makes afterwards admits them again.
func TestRemovedMemberCannotRejoinWithAnOlderLink(t *testing.T) {
	requireTestDB(t)
	cleanup := func() {
		db.DB.Exec(`DELETE FROM collections WHERE owner_id = $1`, rejoinOwner)
		db.DB.Exec(`DELETE FROM collection_member_removals WHERE user_id = $1`, rejoinMember)
	}
	cleanup()
	t.Cleanup(cleanup)

	col, err := db.CreateCollection(rejoinOwner, "Rejoin")
	if err != nil {
		t.Fatal(err)
	}
	oldToken := "rejoin-old-link-token-0123456789abcdef"
	if _, err := db.CreateShareLink(col.ID, rejoinOwner, "write", oldToken, "", nil, nil); err != nil {
		t.Fatal(err)
	}
	if code := acceptLink(t, rejoinMember, oldToken); code != http.StatusOK {
		t.Fatalf("first join: %d", code)
	}

	w := httptest.NewRecorder()
	shareRouter(rejoinOwner).ServeHTTP(w, httptest.NewRequest(http.MethodDelete, "/collections/"+col.ID+"/members/"+rejoinMember, nil))
	if w.Code != http.StatusOK || isMember(t, col.ID, rejoinMember) {
		t.Fatalf("removal: %d, still a member: %v", w.Code, isMember(t, col.ID, rejoinMember))
	}

	if code := acceptLink(t, rejoinMember, oldToken); code != http.StatusForbidden || isMember(t, col.ID, rejoinMember) {
		t.Fatalf("rejoin with the old link: %d, member: %v; want 403 and not a member", code, isMember(t, col.ID, rejoinMember))
	}

	newToken := "rejoin-new-link-token-0123456789abcdef"
	if _, err := db.CreateShareLink(col.ID, rejoinOwner, "read", newToken, "", nil, nil); err != nil {
		t.Fatal(err)
	}
	if code := acceptLink(t, rejoinMember, newToken); code != http.StatusOK || !isMember(t, col.ID, rejoinMember) {
		t.Fatalf("join with a link made after the removal: %d", code)
	}
}

// A suspended owner's link admits no one; lifting the suspension brings it
// back.
func TestSuspendedOwnersLinkAdmitsNoOne(t *testing.T) {
	requireTestDB(t)
	const owner, member = "share-suspended-owner@example.com", "share-suspended-member@example.com"
	cleanup := func() {
		db.DB.Exec(`DELETE FROM collections WHERE owner_id = $1`, owner)
		db.DB.Exec(`DELETE FROM users WHERE user_id = $1`, owner)
	}
	cleanup()
	t.Cleanup(cleanup)
	if _, err := db.DB.Exec(`INSERT INTO users (user_id, username, status) VALUES ($1, 'Owner', $2)`, owner, db.UserStatusSuspended); err != nil {
		t.Fatal(err)
	}
	col, err := db.CreateCollection(owner, "Suspended")
	if err != nil {
		t.Fatal(err)
	}
	token := "suspended-owner-link-token-0123456789"
	if _, err := db.CreateShareLink(col.ID, owner, "read", token, "", nil, nil); err != nil {
		t.Fatal(err)
	}
	if code := acceptLink(t, member, token); code != http.StatusGone || isMember(t, col.ID, member) {
		t.Fatalf("join through a suspended owner's link: %d, member: %v; want 410", code, isMember(t, col.ID, member))
	}
	if _, err := db.DB.Exec(`UPDATE users SET status = $2 WHERE user_id = $1`, owner, db.UserStatusApproved); err != nil {
		t.Fatal(err)
	}
	if code := acceptLink(t, member, token); code != http.StatusOK || !isMember(t, col.ID, member) {
		t.Fatalf("join after the suspension was lifted: %d", code)
	}
}
