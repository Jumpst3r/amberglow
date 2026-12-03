package user

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/Jumpst3r/amberglow/backend/aiusage"
	"github.com/Jumpst3r/amberglow/backend/autofile"
	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/logging"
	"github.com/Jumpst3r/amberglow/backend/middleware"
	"github.com/Jumpst3r/amberglow/backend/tracing"
	"github.com/Jumpst3r/amberglow/backend/workerwake"
	"github.com/gin-gonic/gin"
)

// interactiveSuggestTimeout bounds a suggestion someone is waiting on. A
// picker that has not heard back by then just shows the reader's own
// default.
const interactiveSuggestTimeout = 3 * time.Second

// autofileSuggestionJSON is a suggestion as the web dialog and the extension
// popup receive it: a destination, whether to pre-select it, and up to two
// alternatives. The model's confidence grade stays on the server; there is
// no explanation to show.
type autofileSuggestionJSON struct {
	ID        string `json:"id"`
	Path      string `json:"path"`
	Shared    bool   `json:"shared"`
	OwnerName string `json:"owner_name,omitempty"`
	// Preselect is false for a weak guess, which the picker offers only as
	// an alternative.
	Preselect    bool              `json:"preselect"`
	Alternatives []autofile.Target `json:"alternatives,omitempty"`
}

func toSuggestionJSON(s autofile.Suggestion) *autofileSuggestionJSON {
	if !s.OK() && len(s.Alternatives) == 0 {
		return nil
	}
	out := &autofileSuggestionJSON{
		ID: s.ID, Path: s.Path, Shared: s.Shared, OwnerName: s.OwnerName,
		Preselect: autofile.Preselect(s), Alternatives: s.Alternatives,
	}
	return out
}

// suggestCollectionAsync runs the classifier for a reader who is looking at
// a destination picker. The channel yields nil when auto-filing is off, the
// classifier has nothing to offer, or it ran out of time.
func suggestCollectionAsync(ctx context.Context, userID string, p autofile.PaperSignal) <-chan *autofileSuggestionJSON {
	out := make(chan *autofileSuggestionJSON, 1)
	if db.GetAutoFileMode(userID) == db.AutoFileOff {
		out <- nil
		return out
	}
	go func() {
		// The caller waits on out, so a panic still answers: with no suggestion.
		defer func() {
			if r := recover(); r != nil {
				logging.LogPanic(ctx, "user.suggestCollectionAsync", r)
				out <- nil
			}
		}()
		cctx, cancel := context.WithTimeout(
			aiusage.WithAttribution(ctx, userID, "ingestion_autofile", ""), interactiveSuggestTimeout)
		defer cancel()
		s, err := autofile.Suggest(cctx, userID, p)
		if err != nil {
			logging.Ctx(ctx).Errorf("user autofile suggest: %v", err)
		}
		out <- toSuggestionJSON(s)
	}()
	return out
}

// suggestCollectionHandler answers the extension popup, which knows the
// page's title (and, on publisher pages, its citation meta tags) before the
// PDF is fetched. The popup pre-selects the answer and the reader saves.
func suggestCollectionHandler(c *gin.Context) {
	user := middleware.GetUser(c)
	var body struct {
		Title    string `json:"title"`
		Authors  string `json:"authors"`
		Abstract string `json:"abstract"`
		Venue    string `json:"venue"`
		Year     string `json:"year"`
		URL      string `json:"url"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid JSON body"})
		return
	}
	mode := db.GetAutoFileMode(user.Email)
	if mode == db.AutoFileOff {
		c.JSON(http.StatusOK, gin.H{"mode": mode})
		return
	}
	host := ""
	if isWebURL(body.URL) {
		host = hostOnly(body.URL)
	}
	ctx := tracing.WithContentConsent(c.Request.Context(), db.TraceContentConsent(user.Email), user.Email)
	s := <-suggestCollectionAsync(ctx, user.Email, autofile.PaperSignal{
		Title: body.Title, Authors: body.Authors, Abstract: body.Abstract,
		Venue: body.Venue, Year: body.Year, SourceHost: host,
		CacheKey: "url:" + body.URL,
	})
	c.JSON(http.StatusOK, gin.H{"mode": mode, "suggestion": s})
}

// documentAutofileJSON is the detail pane's view of an automatic decision
// it can still act on.
type documentAutofileJSON struct {
	// Status is "filed" (offer Undo) or "suggested" (offer File it).
	Status       string `json:"status"`
	CollectionID string `json:"collection_id"`
	Path         string `json:"path"`
	Shared       bool   `json:"shared"`
	OwnerName    string `json:"owner_name,omitempty"`
}

// loadActionableAutofile returns the owned document's decision when there is
// still something to offer about it, or nil.
func loadActionableAutofile(userID, docID string) (*db.Document, *db.DocumentAutofile, *documentAutofileJSON, int) {
	doc, err := db.GetDocument(docID)
	if err != nil || doc == nil {
		return nil, nil, nil, http.StatusNotFound
	}
	if doc.UserID != userID {
		return nil, nil, nil, http.StatusForbidden
	}
	rec, err := db.GetDocumentAutofile(docID)
	if err != nil {
		return nil, nil, nil, http.StatusInternalServerError
	}
	if rec == nil || rec.CollectionID == "" ||
		(rec.Status != db.AutoFileStatusFiled && rec.Status != db.AutoFileStatusSuggested) {
		return doc, rec, nil, http.StatusOK
	}
	col, err := db.GetCollectionByID(rec.CollectionID)
	if err != nil || col == nil {
		return doc, rec, nil, http.StatusOK
	}
	path, _ := db.CollectionPath(col.ID)
	if path == "" {
		path = col.Name
	}
	out := &documentAutofileJSON{
		Status: rec.Status, CollectionID: col.ID, Path: path, Shared: col.OwnerID != userID,
	}
	if out.Shared {
		out.OwnerName = ownerDisplayName(col.OwnerID)
	}
	// A filed paper that has since been moved by other means has nothing to
	// undo.
	if rec.Status == db.AutoFileStatusFiled {
		// GetDocument does not load collection_id; read it directly.
		current, err := db.DocumentPrimaryCollectionID(docID)
		if err != nil || current != col.ID {
			return doc, rec, nil, http.StatusOK
		}
	}
	return doc, rec, out, http.StatusOK
}

func getDocumentAutofileHandler(c *gin.Context) {
	user := middleware.GetUser(c)
	_, _, out, status := loadActionableAutofile(user.Email, c.Param("id"))
	if status != http.StatusOK {
		c.JSON(status, gin.H{"error": http.StatusText(status)})
		return
	}
	c.JSON(http.StatusOK, gin.H{"autofile": out})
}

// acceptDocumentAutofileHandler files a paper into its suggested collection.
// A shared collection needs acknowledge_shared: true, which the client sends
// only after showing the reader who else will see the paper.
func acceptDocumentAutofileHandler(c *gin.Context) {
	user := middleware.GetUser(c)
	var body struct {
		AcknowledgeShared bool `json:"acknowledge_shared"`
	}
	_ = c.ShouldBindJSON(&body)

	doc, _, out, status := loadActionableAutofile(user.Email, c.Param("id"))
	if status != http.StatusOK {
		c.JSON(status, gin.H{"error": http.StatusText(status)})
		return
	}
	if out == nil || out.Status != db.AutoFileStatusSuggested {
		c.JSON(http.StatusConflict, gin.H{"error": "there is no suggestion to accept"})
		return
	}
	if out.Shared && !body.AcknowledgeShared {
		c.JSON(http.StatusPreconditionRequired, gin.H{
			"error":      "this is a shared collection; confirm that its members may see this paper",
			"shared":     true,
			"owner_name": out.OwnerName,
		})
		return
	}
	if ok, err := db.UserHasCollectionAccess(user.Email, out.CollectionID, "write"); err != nil || !ok {
		c.JSON(http.StatusForbidden, gin.H{"error": "no write access to this collection"})
		return
	}
	if err := fileDocumentInto(user, doc, out); err != nil {
		logging.Ctx(c.Request.Context()).Errorf("user autofile accept %s: %v", doc.ID, err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to file the paper"})
		return
	}
	if _, err := db.SetDocumentAutofileStatus(doc.ID, db.AutoFileStatusAccepted, db.AutoFileStatusSuggested); err != nil {
		logging.Ctx(c.Request.Context()).Errorf("user autofile accept %s: status: %v", doc.ID, err)
	}
	c.JSON(http.StatusOK, gin.H{"status": "ok", "collection": out.Path, "collection_id": out.CollectionID})
}

// undoDocumentAutofileHandler takes an automatically filed paper back out
// of the collection it was put in.
func undoDocumentAutofileHandler(c *gin.Context) {
	user := middleware.GetUser(c)
	doc, _, out, status := loadActionableAutofile(user.Email, c.Param("id"))
	if status != http.StatusOK {
		c.JSON(status, gin.H{"error": http.StatusText(status)})
		return
	}
	if out == nil || out.Status != db.AutoFileStatusFiled {
		c.JSON(http.StatusConflict, gin.H{"error": "there is nothing to undo"})
		return
	}
	if err := fileDocumentInto(user, doc, nil); err != nil {
		logging.Ctx(c.Request.Context()).Errorf("user autofile undo %s: %v", doc.ID, err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to undo"})
		return
	}
	if _, err := db.SetDocumentAutofileStatus(doc.ID, db.AutoFileStatusReverted, db.AutoFileStatusFiled); err != nil {
		logging.Ctx(c.Request.Context()).Errorf("user autofile undo %s: status: %v", doc.ID, err)
	}
	c.JSON(http.StatusOK, gin.H{"status": "ok"})
}

// dismissDocumentAutofileHandler turns a suggestion down.
func dismissDocumentAutofileHandler(c *gin.Context) {
	user := middleware.GetUser(c)
	doc, err := db.GetDocument(c.Param("id"))
	if err != nil || doc == nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "document not found"})
		return
	}
	if doc.UserID != user.Email {
		c.JSON(http.StatusForbidden, gin.H{"error": "not your document"})
		return
	}
	if _, err := db.SetDocumentAutofileStatus(doc.ID, db.AutoFileStatusDismissed,
		db.AutoFileStatusSuggested, db.AutoFileStatusFiled); err != nil {
		_ = c.Error(err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to dismiss"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"status": "ok"})
}

// fileDocumentInto moves one owned paper into target, or out of every
// collection when target is nil. It is the same write the move dialog and
// shared-collection uploads make: the text path for an owned collection, the
// id alone for a shared one (whose path means nothing in the reader's own
// library), and a deferred search-index update.
func fileDocumentInto(u *middleware.UserClaims, doc *db.Document, target *documentAutofileJSON) error {
	colID, path := "", ""
	if target != nil {
		colID = target.CollectionID
		if !target.Shared {
			path = target.Path
		}
	}
	if err := db.UpdateDocumentFields(doc.ID, map[string]string{"collection": path}); err != nil {
		return err
	}
	if err := db.SyncDocumentCollectionID(doc.ID, colID); err != nil {
		return err
	}
	if err := db.EnqueueCollectionPayloadUpdate(doc.ID, path, colID); err != nil {
		logging.Errorf("user autofile: EnqueueCollectionPayloadUpdate %s: %v", doc.ID, err)
	}
	workerwake.Notify()
	if target != nil && target.Shared {
		name := doc.Description
		if name == "" {
			name = doc.FileName
		}
		_ = db.InsertActivity(colID, u.Email, u.Name, u.AvatarURL, "document_added", map[string]any{
			"document_id": doc.ID, "document_name": name,
		})
	}
	return nil
}

func ownerDisplayName(ownerID string) string {
	if u, err := db.GetUserByID(ownerID); err == nil && u != nil && u.Username != "" {
		return u.Username
	}
	return ownerID
}

func hostOnly(raw string) string {
	raw = strings.TrimPrefix(strings.TrimPrefix(raw, "https://"), "http://")
	if i := strings.IndexAny(raw, "/?#"); i >= 0 {
		raw = raw[:i]
	}
	return raw
}

func getAutoFileModeHandler(c *gin.Context) {
	user := middleware.GetUser(c)
	c.JSON(http.StatusOK, gin.H{"mode": db.GetAutoFileMode(user.Email)})
}

func putAutoFileModeHandler(c *gin.Context) {
	user := middleware.GetUser(c)
	var body struct {
		Mode string `json:"mode"`
	}
	if err := c.ShouldBindJSON(&body); err != nil || !db.ValidAutoFileMode(body.Mode) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "mode must be off, suggest or on"})
		return
	}
	if err := db.SetAutoFileMode(user.Email, body.Mode); err != nil {
		_ = c.Error(err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to save"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"mode": body.Mode})
}

// markAutofileOverridden retires any Undo or suggestion on a paper the reader
// has just moved by hand. Best-effort.
func markAutofileOverridden(docID string) {
	if err := db.MarkAutofileOverridden([]string{docID}); err != nil {
		logging.Errorf("user autofile: mark overridden %s: %v", docID, err)
	}
}
