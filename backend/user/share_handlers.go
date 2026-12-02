package user

import (
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/logging"
	"github.com/Jumpst3r/amberglow/backend/middleware"
	"github.com/Jumpst3r/amberglow/backend/secevent"

	"github.com/gin-gonic/gin"
)

// generateToken creates a 32-byte cryptographically random URL-safe token.
func generateToken() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

// RegisterShareRoutes adds sharing endpoints to the given router group.
func RegisterShareRoutes(r *gin.RouterGroup) {
	// Creating a link, or joining someone's collection, is refused on a
	// single-user install; reading and revoking stay open.
	r.POST("/conversations/:id/share-links", middleware.SharingAllowed(), createConversationShareLinkHandler)
	r.GET("/conversations/:id/share-links", listConversationShareLinksHandler)
	r.PATCH("/conversation-share-links/:id", updateConversationShareLinkHandler)
	r.DELETE("/conversation-share-links/:id", revokeConversationShareLinkHandler)
	r.POST("/collections/:name/share-links", middleware.SharingAllowed(), createShareLinkHandler)
	r.GET("/collections/:name/share-links", listShareLinksHandler)
	r.DELETE("/share-links/:id", revokeShareLinkHandler)
	r.GET("/collections/:name/members", listMembersHandler)
	r.DELETE("/collections/:name/members/:uid", removeMemberHandler)
	r.GET("/collections/:name/activity", activityHandler)
	r.POST("/share/accept", middleware.SharingAllowed(), acceptShareHandler)
	r.GET("/shared-collections", listSharedCollectionsHandler)
	r.DELETE("/shared-collections/:id", leaveSharedCollectionHandler)
	r.GET("/shared/documents", sharedDocumentsHandler)
	r.GET("/shared/highlights", sharedHighlightsHandler)
}

// createConversationShareLinkHandler creates a public, read-only link to a
// completed conversation. The token grants access only to the conversation
// snapshot and the PDFs cited by it; it is not an account credential. It is
// refused when a cited paper's licence does not allow republishing it
// (ConversationRestrictedSources).
func createConversationShareLinkHandler(c *gin.Context) {
	u := middleware.GetUser(c)
	conversationID := c.Param("id")
	conv, err := db.GetConversation(conversationID)
	if err != nil || conv == nil || conv.UserEmail != u.Email {
		c.JSON(http.StatusNotFound, gin.H{"error": "conversation not found"})
		return
	}
	if strings.TrimSpace(conv.Answer) == "" && strings.TrimSpace(conv.StructuredAnswer) == "" {
		c.JSON(http.StatusConflict, gin.H{"error": "conversation is not ready to share"})
		return
	}

	restricted, err := ConversationRestrictedSources(conv)
	if err != nil {
		logging.Ctx(c.Request.Context()).Errorf("conversation share: check licences: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to create share link"})
		return
	}
	if len(restricted) > 0 {
		c.JSON(http.StatusForbidden, gin.H{
			"error":              restrictedShareMessage,
			"code":               "license_restricted",
			"restricted_sources": restricted,
		})
		return
	}

	// The body is optional: a bare POST makes the default, expiring link.
	var body struct {
		// NeverExpires opts the link out of the default 24-hour expiry,
		// keeping it usable until it is revoked.
		NeverExpires bool `json:"never_expires"`
	}
	if c.Request.ContentLength > 0 {
		if err := c.ShouldBindJSON(&body); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid request body"})
			return
		}
	}

	token, err := generateToken()
	if err != nil {
		logging.Ctx(c.Request.Context()).Errorf("conversation share: generate token: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to generate share link"})
		return
	}
	link, err := db.CreateConversationShareLink(conversationID, u.Email, token, conversationShareExpiry(body.NeverExpires))
	if err != nil {
		logging.Ctx(c.Request.Context()).Errorf("conversation share: create link: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to create share link"})
		return
	}

	secevent.Record(c, secevent.Event{Type: secevent.ConvLinkCreated, Subject: u.Email, Target: link.ID, Detail: map[string]any{"conversation_id": conversationID, "never_expires": body.NeverExpires}})
	c.JSON(http.StatusCreated, conversationShareJSON(c, link))
}

// conversationShareExpiry is when a new or updated link expires: 24 hours
// from now by default, or never (nil) when the owner asks for that.
func conversationShareExpiry(neverExpires bool) *time.Time {
	if neverExpires {
		return nil
	}
	t := time.Now().Add(conversationShareDefaultTTL)
	return &t
}

func conversationShareJSON(c *gin.Context, link *db.ConversationShareLink) gin.H {
	scheme := "https"
	if c.Request.TLS == nil && c.Request.URL.Scheme != "" {
		scheme = c.Request.URL.Scheme
	}
	return gin.H{
		"id":         link.ID,
		"token":      link.Token,
		"url":        scheme + "://" + c.Request.Host + "/share/conversation/" + link.Token,
		"created_at": link.CreatedAt,
		"expires_at": link.ExpiresAt,
	}
}

// listConversationShareLinksHandler returns the owner's live links to one
// conversation, so the share menu can show (and revoke) a link made earlier
// instead of minting another one each time.
func listConversationShareLinksHandler(c *gin.Context) {
	u := middleware.GetUser(c)
	conv, err := db.GetConversation(c.Param("id"))
	if err != nil || conv == nil || conv.UserEmail != u.Email {
		c.JSON(http.StatusNotFound, gin.H{"error": "conversation not found"})
		return
	}
	links, err := db.ListLiveConversationShareLinks(conv.ID, u.Email)
	if err != nil {
		logging.Ctx(c.Request.Context()).Errorf("conversation share: list links: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to list share links"})
		return
	}
	out := make([]gin.H, 0, len(links))
	for i := range links {
		out = append(out, conversationShareJSON(c, &links[i]))
	}
	// Whether a link can be made (or still works) at all, so the share menu
	// can say why not before the owner tries.
	restricted, err := ConversationRestrictedSources(conv)
	if err != nil {
		logging.Ctx(c.Request.Context()).Errorf("conversation share: check licences: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to list share links"})
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"links":              out,
		"shareable":          len(restricted) == 0,
		"restricted_sources": restricted,
	})
}

// updateConversationShareLinkHandler switches a live link between expiring
// (24 hours from now) and permanent. It cannot revive a revoked or expired link.
func updateConversationShareLinkHandler(c *gin.Context) {
	u := middleware.GetUser(c)
	var body struct {
		NeverExpires *bool `json:"never_expires"`
	}
	if err := c.ShouldBindJSON(&body); err != nil || body.NeverExpires == nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "never_expires is required"})
		return
	}
	link, err := db.SetConversationShareLinkExpiry(c.Param("id"), u.Email, conversationShareExpiry(*body.NeverExpires))
	if err != nil {
		if err != sql.ErrNoRows {
			logging.Ctx(c.Request.Context()).Errorf("conversation share: update link: %v", err)
		}
		c.JSON(http.StatusNotFound, gin.H{"error": "share link not found"})
		return
	}
	secevent.Record(c, secevent.Event{Type: secevent.ConvLinkExpiryChange, Subject: u.Email, Target: link.ID, Detail: map[string]any{"never_expires": *body.NeverExpires}})
	c.JSON(http.StatusOK, conversationShareJSON(c, link))
}

func revokeConversationShareLinkHandler(c *gin.Context) {
	u := middleware.GetUser(c)
	if err := db.RevokeConversationShareLink(c.Param("id"), u.Email); err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "share link not found"})
		return
	}
	secevent.Record(c, secevent.Event{Type: secevent.ConvLinkRevoked, Subject: u.Email, Target: c.Param("id")})
	c.JSON(http.StatusOK, gin.H{"status": "ok"})
}

const conversationShareDefaultTTL = 24 * time.Hour

// createShareLinkHandler generates a reusable share link for a collection.
func createShareLinkHandler(c *gin.Context) {
	u := middleware.GetUser(c)
	collectionID := c.Param("name")

	col, err := db.GetCollectionByID(collectionID)
	if err != nil || col == nil || col.OwnerID != u.Email {
		c.JSON(http.StatusNotFound, gin.H{"error": "collection not found"})
		return
	}

	var body struct {
		Permission    string   `json:"permission"`
		Note          string   `json:"note"`
		PreviewDocIDs []string `json:"preview_doc_ids"`
		// NeverExpires opts the link out of the default 24-hour expiry, keeping
		// it usable until it is revoked.
		NeverExpires bool `json:"never_expires"`
	}
	if err := c.ShouldBindJSON(&body); err != nil || (body.Permission != "read" && body.Permission != "write") {
		c.JSON(http.StatusBadRequest, gin.H{"error": "permission must be 'read' or 'write'"})
		return
	}

	// Links expire 24 hours after creation by default; the owner can opt out to
	// mint a link that lasts until it is revoked.
	var expiresAt *time.Time
	if !body.NeverExpires {
		t := time.Now().Add(shareLinkDefaultTTL)
		expiresAt = &t
	}

	// Trim the note and cap it so a single link can't carry an essay onto the
	// public landing page.
	note := strings.TrimSpace(body.Note)
	if len(note) > 500 {
		note = note[:500]
	}

	// Keep only IDs of documents that actually live in this collection, and cap
	// the curated set to the number of preview slots the landing page renders.
	previewIDs := filterPreviewDocIDs(collectionID, body.PreviewDocIDs, sharePreviewLimit)

	token, err := generateToken()
	if err != nil {
		logging.Ctx(c.Request.Context()).Errorf("share: generateToken error: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to generate token"})
		return
	}

	sl, err := db.CreateShareLink(collectionID, u.Email, body.Permission, token, note, previewIDs, expiresAt)
	if err != nil {
		logging.Ctx(c.Request.Context()).Errorf("share: CreateShareLink error: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to create share link"})
		return
	}

	scheme := "https"
	if c.Request.TLS == nil {
		scheme = c.Request.URL.Scheme
		if scheme == "" {
			scheme = "https"
		}
	}
	url := scheme + "://" + c.Request.Host + "/share/" + sl.Token
	secevent.Record(c, secevent.Event{
		Type:    secevent.ShareLinkCreated,
		Subject: u.Email,
		Target:  sl.ID,
		Detail:  map[string]any{"collection_id": collectionID, "permission": sl.Permission, "never_expires": body.NeverExpires},
	})

	c.JSON(http.StatusCreated, gin.H{
		"id":              sl.ID,
		"token":           sl.Token,
		"url":             url,
		"permission":      sl.Permission,
		"created_at":      sl.CreatedAt,
		"note":            sl.Note,
		"preview_doc_ids": sl.PreviewDocIDs,
		"expires_at":      sl.ExpiresAt,
	})
}

// shareLinkDefaultTTL is how long a new share link stays valid unless the owner
// opts into a non-expiring link.
const shareLinkDefaultTTL = 24 * time.Hour

// sharePreviewLimit is the number of preview thumbnails the landing page fans
// out; it bounds both the default preview query and a curated selection.
const sharePreviewLimit = 6

// filterPreviewDocIDs returns the subset of ids that belong to collectionID,
// de-duplicated, order-preserving, and capped at limit. Returns nil when no
// valid IDs remain so the link falls back to the default recent-documents
// preview.
func filterPreviewDocIDs(collectionID string, ids []string, limit int) []string {
	if len(ids) == 0 {
		return nil
	}
	valid, err := db.PreviewDocumentsByIDs(collectionID, ids)
	if err != nil {
		logging.Errorf("share: filterPreviewDocIDs PreviewDocumentsByIDs error: %v", err)
		return nil
	}
	allowed := make(map[string]bool, len(valid))
	for _, d := range valid {
		allowed[d.ID] = true
	}
	seen := make(map[string]bool, len(ids))
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		if allowed[id] && !seen[id] {
			seen[id] = true
			out = append(out, id)
			if len(out) >= limit {
				break
			}
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// listShareLinksHandler returns all share links for a collection (owner only).
func listShareLinksHandler(c *gin.Context) {
	u := middleware.GetUser(c)
	collectionID := c.Param("name")

	col, err := db.GetCollectionByID(collectionID)
	if err != nil || col == nil || col.OwnerID != u.Email {
		c.JSON(http.StatusNotFound, gin.H{"error": "collection not found"})
		return
	}

	links, err := db.ListShareLinksByCollection(collectionID)
	if err != nil {
		logging.Ctx(c.Request.Context()).Errorf("share: ListShareLinks error: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to list share links"})
		return
	}
	if links == nil {
		links = []db.ShareLink{}
	}
	c.JSON(http.StatusOK, links)
}

// revokeShareLinkHandler marks a share link as revoked (owner only).
func revokeShareLinkHandler(c *gin.Context) {
	u := middleware.GetUser(c)
	linkID := c.Param("id")

	if err := db.RevokeShareLink(linkID, u.Email); err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "share link not found"})
		return
	}
	secevent.Record(c, secevent.Event{Type: secevent.ShareLinkRevoked, Subject: u.Email, Target: linkID})
	c.JSON(http.StatusOK, gin.H{"status": "ok"})
}

// listMembersHandler returns all members of a collection (owner or member).
func listMembersHandler(c *gin.Context) {
	u := middleware.GetUser(c)
	collectionID := c.Param("name")

	hasAccess, err := db.UserHasCollectionAccess(u.Email, collectionID, "read")
	if err != nil || !hasAccess {
		c.JSON(http.StatusNotFound, gin.H{"error": "collection not found"})
		return
	}

	members, err := db.ListCollectionMembers(collectionID)
	if err != nil {
		logging.Ctx(c.Request.Context()).Errorf("share: ListCollectionMembers error: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to list members"})
		return
	}
	if members == nil {
		members = []db.Collaborator{}
	}
	c.JSON(http.StatusOK, members)
}

// removeMemberHandler removes a member from a collection (owner only).
func removeMemberHandler(c *gin.Context) {
	u := middleware.GetUser(c)
	collectionID := c.Param("name")
	memberUID := c.Param("uid")

	col, err := db.GetCollectionByID(collectionID)
	if err != nil || col == nil || col.OwnerID != u.Email {
		c.JSON(http.StatusNotFound, gin.H{"error": "collection not found"})
		return
	}

	if err := db.RemoveCollectionMember(collectionID, memberUID); err != nil {
		logging.Ctx(c.Request.Context()).Errorf("share: RemoveCollectionMember error: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to remove member"})
		return
	}
	// The removed member is the account whose access changed; the owner acted.
	secevent.Record(c, secevent.Event{Type: secevent.ShareMemberRemoved, Subject: memberUID, Actor: u.Email, Target: collectionID})
	c.JSON(http.StatusOK, gin.H{"status": "ok"})
}

// activityHandler returns recent activity for a shared collection.
func activityHandler(c *gin.Context) {
	u := middleware.GetUser(c)
	collectionID := c.Param("name")

	hasAccess, err := db.UserHasCollectionAccess(u.Email, collectionID, "read")
	if err != nil || !hasAccess {
		c.JSON(http.StatusNotFound, gin.H{"error": "collection not found"})
		return
	}

	limit := 20
	if l := c.Query("limit"); l != "" {
		if n, err := strconv.Atoi(l); err == nil && n > 0 && n <= 100 {
			limit = n
		}
	}

	entries, err := db.ListActivity(collectionID, limit)
	if err != nil {
		logging.Ctx(c.Request.Context()).Errorf("share: ListActivity error: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to list activity"})
		return
	}
	if entries == nil {
		entries = []db.ActivityEntry{}
	}
	c.JSON(http.StatusOK, entries)
}

// acceptShareHandler accepts a share link and adds the user as a member.
func acceptShareHandler(c *gin.Context) {
	u := middleware.GetUser(c)

	var body struct {
		Token string `json:"token" binding:"required"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "token is required"})
		return
	}

	sl, err := db.GetShareLinkByToken(body.Token)
	if err != nil || sl == nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "share link not found"})
		return
	}
	if sl.Revoked {
		c.JSON(http.StatusGone, gin.H{"error": "this share link has been revoked"})
		return
	}
	if sl.IsExpired() {
		c.JSON(http.StatusGone, gin.H{"error": "this share link has expired"})
		return
	}

	// Fetch collection to check ownership.
	col, err := db.GetCollectionByID(sl.CollectionID)
	if err != nil || col == nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "collection not found"})
		return
	}
	if col.OwnerID == u.Email {
		c.JSON(http.StatusConflict, gin.H{"error": "you already own this collection"})
		return
	}

	if err := db.AddCollectionMember(sl.CollectionID, u.Email, sl.Permission, sl.ID); err != nil {
		logging.Ctx(c.Request.Context()).Errorf("share: AddCollectionMember error: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to join collection"})
		return
	}
	secevent.Record(c, secevent.Event{Type: secevent.ShareAccepted, Subject: u.Email, Target: col.ID, Detail: map[string]any{"share_link_id": sl.ID, "permission": sl.Permission}})

	c.JSON(http.StatusOK, gin.H{
		"id":         col.ID,
		"name":       col.Name,
		"owner_name": db.GetDisplayName(col.OwnerID),
		"permission": sl.Permission,
	})
}

// listSharedCollectionsHandler returns collections shared with the current user.
func listSharedCollectionsHandler(c *gin.Context) {
	u := middleware.GetUser(c)

	shared, err := db.ListSharedCollectionsForUser(u.Email)
	if err != nil {
		logging.Ctx(c.Request.Context()).Errorf("share: ListSharedCollections error: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to list shared collections"})
		return
	}
	if shared == nil {
		shared = []db.SharedCollection{}
	}
	c.JSON(http.StatusOK, shared)
}

// leaveSharedCollectionHandler removes the current user from a shared collection.
func leaveSharedCollectionHandler(c *gin.Context) {
	u := middleware.GetUser(c)
	collectionID := c.Param("id")

	if err := db.RemoveCollectionMember(collectionID, u.Email); err != nil {
		logging.Ctx(c.Request.Context()).Errorf("share: leaveSharedCollection error: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to leave collection"})
		return
	}
	secevent.Record(c, secevent.Event{Type: secevent.ShareLeft, Subject: u.Email, Target: collectionID})
	c.JSON(http.StatusOK, gin.H{"status": "ok"})
}

// sharedDocumentsHandler returns documents in a shared collection.
func sharedDocumentsHandler(c *gin.Context) {
	u := middleware.GetUser(c)
	collectionID := c.Query("collection_id")
	if collectionID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "collection_id is required"})
		return
	}

	hasAccess, err := db.UserHasCollectionAccess(u.Email, collectionID, "read")
	if err != nil || !hasAccess {
		c.JSON(http.StatusNotFound, gin.H{"error": "collection not found"})
		return
	}

	docs, err := db.ListDocumentsByCollectionIDForUser(collectionID, u.Email)
	if err != nil {
		logging.Ctx(c.Request.Context()).Errorf("share: ListDocumentsByCollectionIDForUser error: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to list documents"})
		return
	}
	if docs == nil {
		docs = []db.Document{}
	}
	c.JSON(http.StatusOK, docs)
}

// sharedHighlightsHandler returns all users' highlights for a document in a
// shared collection.
func sharedHighlightsHandler(c *gin.Context) {
	u := middleware.GetUser(c)
	docID := c.Query("document_id")
	if docID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "document_id is required"})
		return
	}

	// Resolve the document's collection and check access.
	col, err := db.GetCollectionForDocument(docID)
	if err != nil || col == nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "document not found"})
		return
	}

	hasAccess, err := db.UserHasCollectionAccess(u.Email, col.ID, "read")
	if err != nil || !hasAccess {
		c.JSON(http.StatusNotFound, gin.H{"error": "document not found"})
		return
	}

	highlights, err := db.ListHighlightsByDocumentAllUsers(docID)
	if err != nil {
		logging.Ctx(c.Request.Context()).Errorf("share: ListHighlightsByDocumentAllUsers error: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to list highlights"})
		return
	}
	if highlights == nil {
		highlights = []db.Highlight{}
	}
	c.JSON(http.StatusOK, highlights)
}
