// Package libraryassistant provides the review-first, in-product entry point
// for library organization. The model can propose a plan but never changes a
// document directly: the browser only sends selected proposal IDs back to this
// package, which re-authorizes every document before filing it.
package libraryassistant

import (
	"fmt"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/Jumpst3r/amberglow/backend/aiusage"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/library"
	"github.com/Jumpst3r/amberglow/backend/llm"
	"github.com/Jumpst3r/amberglow/backend/middleware"
	"github.com/Jumpst3r/amberglow/backend/tracing"
)

// RegisterRoutes adds the assistant endpoints to an authenticated /user group.
// rateLimiter must protect the planning endpoint because it invokes the LLM.
func RegisterRoutes(r *gin.RouterGroup, rateLimiter gin.HandlerFunc) {
	r.POST("/assistant/organize/plan", rateLimiter, organizePlanHandler)
	r.POST("/assistant/organize/apply", applyOrganizationHandler)
}

type organizePlanRequest struct {
	// DocumentIDs optionally limits the plan to explicitly selected papers. If
	// omitted, the assistant works on every uncategorized paper owned by the
	// caller.
	DocumentIDs []string `json:"document_ids,omitempty"`
	// Collection scopes a plan to papers filed directly in one owned collection.
	// The proposed destinations are constrained to new or existing direct
	// children of that collection.
	Collection string `json:"collection,omitempty"`
	// Hint is an optional one-line steer from the reader — "group by method,
	// not topic". It is the only free text the caller contributes to the
	// prompt, so it is trimmed to a length that cannot carry a document of
	// its own and handed to the model as a clearly labelled preference.
	Hint string `json:"hint,omitempty"`
	// ExistingOnly keeps the plan to collections the reader already has. It is
	// enforced on the model's answer rather than merely asked for.
	ExistingOnly bool `json:"existing_only,omitempty"`
}

// hintLimit keeps the steer a steer. Anything longer is a payload rather than
// a preference, and the plan is better served by the metadata it already has.
const hintLimit = 280

type assignment struct {
	DocumentID string `json:"document_id"`
	Collection string `json:"collection"`
}

type planGroup struct {
	Collection string `json:"collection"`
	Rationale  string `json:"rationale"`
	// Existing says the destination is a collection the reader already has,
	// and ExistingCount how many papers it holds, so the review can tell
	// "joins 24 papers" apart from "creates something new".
	Existing      bool           `json:"existing"`
	ExistingCount int            `json:"existing_count,omitempty"`
	Documents     []planDocument `json:"documents"`
}

type planDocument struct {
	ID      string `json:"id"`
	Title   string `json:"title"`
	Authors string `json:"authors,omitempty"`
	Venue   string `json:"venue,omitempty"`
	Year    string `json:"year,omitempty"`
	From    string `json:"from_collection"`
}

type organizePlanResponse struct {
	ID               string      `json:"id"`
	Summary          string      `json:"summary"`
	ParentCollection string      `json:"parent_collection,omitempty"`
	Groups           []planGroup `json:"groups"`
	// Unplaced is every paper in scope the plan leaves where it is: no
	// collection fit and it had no company for a new one. The review shows
	// them so a reader can still file them by hand.
	Unplaced           []planDocument `json:"unplaced"`
	PlannedDocumentIDs []string       `json:"planned_document_ids"`
	// ScopeDocumentIDs is every paper this plan authorizes, including the ones
	// the model left unplaced. The review screen needs it to know which papers
	// it may still file when it replays a board onto a freshly made plan.
	ScopeDocumentIDs []string `json:"scope_document_ids,omitempty"`
	// ExpiresAt lets the review screen say how long it has before the plan is
	// gone, rather than discovering it at apply time.
	ExpiresAt time.Time `json:"expires_at,omitempty"`
	// Deferred counts papers in scope that this plan did not read because the
	// scope was larger than one plan covers. They are untouched; planning
	// again after applying picks them up.
	Deferred int `json:"deferred,omitempty"`
}

// organizationPlan stays server-side for the short review window. The client
// receives its ID and may choose destinations for the proposed papers, but
// can never introduce a new document ID or move a scoped plan outside its
// direct child collections. Plans live in memory: a restarted API expires
// them, and the reader plans again rather than applying an old snapshot.
type organizationPlan struct {
	mu         sync.Mutex
	OwnerID    string
	ParentPath string
	// Assignments is what the model proposed, used only when an apply request
	// names document_ids instead of moves.
	Assignments map[string]assignment
	// Snapshots covers every paper the plan was allowed to touch, not only the
	// ones the model placed. The review screen lets a reader move any paper in
	// the plan into any destination, so the plan is a scope token: it says
	// which papers were authorized and what they looked like, and the reader
	// says where they go.
	Snapshots map[string]documentSnapshot
	ExpiresAt time.Time
	Applied   bool
}

type documentSnapshot struct {
	Collection string
	UpdatedAt  time.Time
}

var organizationPlans sync.Map // map[string]*organizationPlan

const planLifetime = 15 * time.Minute

func organizePlanHandler(c *gin.Context) {
	user := middleware.GetUser(c)
	if user == nil {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "authentication required"})
		return
	}
	cleanupExpiredPlans()

	var req organizePlanRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid request"})
		return
	}

	docs, parentPath, err := planDocuments(user.Email, req)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if len(docs) == 0 {
		summary := "There are no uncategorized papers ready to organize."
		if parentPath != "" {
			summary = "There are no papers filed directly in this collection ready to organize."
		}
		c.JSON(http.StatusOK, organizePlanResponse{
			Summary: summary, ParentCollection: parentPath, Groups: []planGroup{}, Unplaced: []planDocument{},
		})
		return
	}

	deferred := 0
	if len(docs) > maxPlanPapers {
		deferred = len(docs) - maxPlanPapers
		docs = docs[:maxPlanPapers]
	}

	existing, err := existingCollections(user.Email)
	if err != nil {
		_ = c.Error(err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "could not read collections"})
		return
	}

	overviews, err := db.GetDocumentOverviews(documentIDs(docs))
	if err != nil {
		_ = c.Error(err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "could not read paper overviews"})
		return
	}
	hint := strings.TrimSpace(req.Hint)
	if len(hint) > hintLimit {
		hint = clip(hint, hintLimit)
	}
	rules := planRules{ParentPath: parentPath, Existing: existing, ExistingOnly: req.ExistingOnly}
	prompt, err := planPrompt(docs, rules, overviews, hint)
	if err != nil {
		_ = c.Error(err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "could not prepare the organization request"})
		return
	}
	usageCtx := aiusage.WithAttribution(c.Request.Context(), user.Email, "library_organize", "")
	usageCtx = tracing.WithContentConsent(usageCtx, db.TraceContentConsent(user.Email), user.Email)
	content, _, err := llm.ChatCompletionWithModel(usageCtx, []llm.Message{
		{Role: "system", Content: systemPromptFor(rules)},
		{Role: "user", Content: prompt},
	}, "heavy", llm.WithResponseFormat(organizeResponseFormat))
	if err != nil {
		_ = c.Error(err)
		c.JSON(http.StatusBadGateway, gin.H{"error": "the assistant could not create a plan"})
		return
	}

	plan, err := normalizeModelPlan(content, docs, rules)
	if err != nil {
		_ = c.Error(err)
		c.JSON(http.StatusBadGateway, gin.H{"error": "the assistant returned an invalid plan"})
		return
	}
	plan.Deferred = deferred
	planID := uuid.NewString()
	plan.ID = planID
	plan.ParentCollection = parentPath
	plan.ScopeDocumentIDs = documentIDs(docs)
	stored := newOrganizationPlan(user.Email, parentPath, plan, docs)
	plan.ExpiresAt = stored.ExpiresAt
	organizationPlans.Store(planID, stored)
	c.JSON(http.StatusOK, plan)
}

func cleanupExpiredPlans() {
	now := time.Now()
	organizationPlans.Range(func(key, value any) bool {
		plan := value.(*organizationPlan)
		plan.mu.Lock()
		expired := now.After(plan.ExpiresAt) || plan.Applied
		plan.mu.Unlock()
		if expired {
			organizationPlans.Delete(key)
		}
		return true
	})
}

func newOrganizationPlan(ownerID, parentPath string, response organizePlanResponse, docs []db.Document) *organizationPlan {
	plan := &organizationPlan{
		OwnerID: ownerID, ParentPath: parentPath, Assignments: make(map[string]assignment),
		Snapshots: make(map[string]documentSnapshot), ExpiresAt: time.Now().Add(planLifetime),
	}
	for _, group := range response.Groups {
		for _, doc := range group.Documents {
			plan.Assignments[doc.ID] = assignment{DocumentID: doc.ID, Collection: group.Collection}
		}
	}
	for _, doc := range docs {
		plan.Snapshots[doc.ID] = documentSnapshot{Collection: doc.Collection, UpdatedAt: doc.UpdatedAt}
	}
	return plan
}

func planDocuments(ownerID string, req organizePlanRequest) ([]db.Document, string, error) {
	if strings.TrimSpace(req.Collection) != "" {
		if len(req.DocumentIDs) > 0 {
			return nil, "", fmt.Errorf("choose either a collection or individual papers")
		}
		collection, err := library.Resolve(ownerID, req.Collection)
		if err != nil {
			return nil, "", err
		}
		if collection == nil {
			return nil, "", fmt.Errorf("collection not found")
		}
		path, err := db.CollectionPath(collection.ID)
		if err != nil || path == "" {
			return nil, "", fmt.Errorf("collection not found")
		}
		docs, err := db.ListDocumentsByCollectionIDForUser(collection.ID, ownerID)
		if err != nil {
			return nil, "", err
		}
		// The collection could already have a hierarchy. Leave papers in its
		// nested children alone; this is a conservative tool for turning flat
		// papers at the current level into a first layer of sub-collections.
		out := make([]db.Document, 0, len(docs))
		for _, doc := range docs {
			if doc.UserID != ownerID || doc.Collection != path || stillImporting(doc) {
				continue
			}
			out = append(out, doc)
		}
		return out, path, nil
	}

	docs, err := ownPlanDocuments(ownerID, req.DocumentIDs)
	return docs, "", err
}

func ownPlanDocuments(ownerID string, requested []string) ([]db.Document, error) {
	docs, err := db.ListDocumentsByUserID(ownerID)
	if err != nil {
		return nil, err
	}
	byID := make(map[string]db.Document, len(docs))
	for _, doc := range docs {
		// A collection owner can see an uploaded collaborator's paper, but the
		// initial assistant only reshapes papers the caller owns.
		if doc.UserID == ownerID {
			byID[doc.ID] = doc
		}
	}

	if len(requested) > 0 {
		out := make([]db.Document, 0, len(requested))
		seen := make(map[string]bool, len(requested))
		for _, id := range requested {
			if seen[id] {
				continue
			}
			seen[id] = true
			doc, ok := byID[id]
			if !ok {
				return nil, fmt.Errorf("one or more selected papers are unavailable")
			}
			// Picked while its PDF was still processing: left where it is.
			if stillImporting(doc) {
				continue
			}
			out = append(out, doc)
		}
		return out, nil
	}

	out := make([]db.Document, 0, len(docs))
	for _, doc := range docs {
		if doc.UserID != ownerID || !unfiled(doc) || stillImporting(doc) {
			continue
		}
		out = append(out, doc)
	}
	return out, nil
}

// unfiled reports a paper in no collection at all: the library's Unfiled
// shelf. Collections is the full membership set; the legacy single Collection
// can be empty for a paper that is filed elsewhere, so it alone does not say
// the paper is loose.
func unfiled(doc db.Document) bool {
	return len(doc.Collections) == 0 && strings.TrimSpace(doc.Collection) == ""
}

// stillImporting reports a paper whose import has not finished: its PDF is
// still being processed (or, for a list that does not already leave them
// out, its row is still being written). The organizer neither plans nor
// counts it; the library greys it out and holds back its actions until the
// import settles, so it is filed once it is whole.
func stillImporting(doc db.Document) bool {
	return doc.ImportState == db.ImportStatePDFPending || doc.ImportState == db.ImportStateWriting
}

func documentIDs(docs []db.Document) []string {
	ids := make([]string, 0, len(docs))
	for _, doc := range docs {
		ids = append(ids, doc.ID)
	}
	return ids
}

func isDirectChildOf(path, parentPath string) bool {
	if parentPath == "" {
		return true
	}
	parent := db.SplitCollectionPath(parentPath)
	candidate := db.SplitCollectionPath(path)
	if len(candidate) != len(parent)+1 {
		return false
	}
	for i := range parent {
		if candidate[i] != parent[i] {
			return false
		}
	}
	return true
}

func documentTitle(doc db.Document) string {
	if title := strings.TrimSpace(doc.Description); title != "" {
		return title
	}
	return doc.FileName
}

type applyOrganizationRequest struct {
	PlanID      string       `json:"plan_id"`
	DocumentIDs []string     `json:"document_ids,omitempty"`
	Moves       []assignment `json:"moves,omitempty"`
}

// appliedMove is what actually happened to one paper, including where it came
// from — enough for the browser to offer an undo without holding its own copy
// of the library.
type appliedMove struct {
	DocumentID string `json:"document_id"`
	From       string `json:"from_collection"`
	Collection string `json:"collection"`
}

type failedMove struct {
	DocumentID string `json:"document_id"`
	Collection string `json:"collection"`
}

type applyOrganizationResponse struct {
	Moved                    int           `json:"moved"`
	CollectionsCreatedOrUsed int           `json:"collections_created_or_used"`
	Moves                    []appliedMove `json:"moves"`
	// Created names the destinations that did not exist before this apply, so
	// the confirmation can say what is new in the tree.
	Created []string `json:"created,omitempty"`
	// Failed is the honest half of a partial apply: filing is per collection
	// and can stop halfway, and a reader who is told "nothing happened" when
	// nine of twelve papers moved has been told the wrong thing.
	Failed []failedMove `json:"failed,omitempty"`
}

// errorCode names the recoverable failures so the browser can act on them
// rather than parse prose. Both mean the same thing to a reader mid-review:
// the plan behind their board is gone, and the board is still good.
const (
	codePlanExpired  = "plan_expired"
	codePlanConflict = "plan_conflict"
)

func applyOrganizationHandler(c *gin.Context) {
	user := middleware.GetUser(c)
	if user == nil {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "authentication required"})
		return
	}
	var req applyOrganizationRequest
	if err := c.ShouldBindJSON(&req); err != nil || strings.TrimSpace(req.PlanID) == "" || (len(req.DocumentIDs) == 0 && len(req.Moves) == 0) || (len(req.DocumentIDs) > 0 && len(req.Moves) > 0) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "choose at least one proposed move"})
		return
	}
	stored, ok := organizationPlans.Load(req.PlanID)
	if !ok {
		c.JSON(http.StatusGone, gin.H{"error": "this plan has expired. Create a new plan.", "code": codePlanExpired})
		return
	}
	plan := stored.(*organizationPlan)
	plan.mu.Lock()
	defer plan.mu.Unlock()
	if plan.OwnerID != user.Email {
		c.JSON(http.StatusForbidden, gin.H{"error": "this plan is unavailable"})
		return
	}
	if plan.Applied || time.Now().After(plan.ExpiresAt) {
		organizationPlans.Delete(req.PlanID)
		c.JSON(http.StatusGone, gin.H{"error": "this plan has expired. Create a new plan.", "code": codePlanExpired})
		return
	}

	docs, err := db.ListDocumentsByUserID(user.Email)
	if err != nil {
		_ = c.Error(err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "could not verify papers"})
		return
	}
	available := make(map[string]db.Document, len(docs))
	for _, doc := range docs {
		available[doc.ID] = doc
	}
	moves := req.Moves
	if len(moves) == 0 {
		moves = make([]assignment, 0, len(req.DocumentIDs))
		for _, id := range req.DocumentIDs {
			planned, ok := plan.Assignments[id]
			if !ok {
				c.JSON(http.StatusBadRequest, gin.H{"error": "a paper was not part of this plan"})
				return
			}
			moves = append(moves, planned)
		}
	}

	byCollection := make(map[string][]string)
	seen := make(map[string]bool, len(moves))
	for _, move := range moves {
		id := move.DocumentID
		if seen[id] {
			c.JSON(http.StatusBadRequest, gin.H{"error": "a paper appears more than once"})
			return
		}
		seen[id] = true
		// The plan authorizes a set of papers, not one destination each: the
		// reader may have dragged this paper out of the group the model put it
		// in, and that is the point of reviewing a plan.
		snapshot, planned := plan.Snapshots[id]
		if !planned {
			c.JSON(http.StatusBadRequest, gin.H{"error": "a paper was not part of this plan"})
			return
		}
		doc, ok := available[id]
		if !ok || doc.UserID != user.Email {
			c.JSON(http.StatusForbidden, gin.H{"error": "one or more papers are unavailable"})
			return
		}
		// A stale-plan guard prevents the assistant from overwriting a manual
		// move in another tab between review and apply. Nothing has been filed
		// at this point, so the conflict is total: the browser can re-plan the
		// same scope and replay the board it already has.
		if doc.Collection != snapshot.Collection || !doc.UpdatedAt.Equal(snapshot.UpdatedAt) {
			c.JSON(http.StatusConflict, gin.H{"error": "a paper changed after this plan was made. Refresh and create a new plan.", "code": codePlanConflict})
			return
		}
		path := strings.TrimSpace(move.Collection)
		if err := library.ValidatePath(path); err != nil || !isDirectChildOf(path, plan.ParentPath) {
			c.JSON(http.StatusBadRequest, gin.H{"error": "an invalid collection was proposed"})
			return
		}
		byCollection[path] = append(byCollection[path], id)
	}

	// One collection at a time, and a failure in one does not discard what the
	// others did — or what this one did before it stopped. FileDocuments files
	// in order and reports how many it got through, so the papers it did move
	// are the ones the reader is told about.
	response := applyOrganizationResponse{Moves: []appliedMove{}}
	before := make(map[string]bool)
	if existing, err := existingCollections(user.Email); err == nil {
		for _, col := range existing {
			before[strings.ToLower(col.Path)] = true
		}
	} else {
		before = nil
	}
	paths := make([]string, 0, len(byCollection))
	for path := range byCollection {
		paths = append(paths, path)
	}
	sort.Strings(paths)
	for _, path := range paths {
		ids := byCollection[path]
		result, err := library.FileDocuments(user.Email, ids, path)
		if filedAny := result.Filed > 0; filedAny && before != nil && !before[strings.ToLower(result.Path)] {
			response.Created = append(response.Created, result.Path)
		}
		filed := result.Filed
		if filed > len(ids) {
			filed = len(ids)
		}
		for _, id := range ids[:filed] {
			response.Moves = append(response.Moves, appliedMove{
				DocumentID: id, From: available[id].Collection, Collection: result.Path,
			})
		}
		if err != nil {
			for _, id := range ids[filed:] {
				response.Failed = append(response.Failed, failedMove{DocumentID: id, Collection: path})
			}
			continue
		}
	}
	response.Moved = len(response.Moves)
	response.CollectionsCreatedOrUsed = len(byCollection)
	// A plan is spent once anything moved: replaying it would file papers whose
	// snapshots no longer hold. A plan that moved nothing at all is left alone,
	// so a transient database failure does not also cost the reader their review.
	if response.Moved > 0 {
		plan.Applied = true
		organizationPlans.Delete(req.PlanID)
	}
	if response.Moved == 0 && len(response.Failed) > 0 {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "could not apply the organization plan"})
		return
	}
	c.JSON(http.StatusOK, response)
}
