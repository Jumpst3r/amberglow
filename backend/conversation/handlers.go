package conversation

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/Jumpst3r/amberglow/backend/aiusage"
	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/logging"
	"github.com/Jumpst3r/amberglow/backend/logsafe"
	"github.com/Jumpst3r/amberglow/backend/middleware"
	"github.com/Jumpst3r/amberglow/backend/rag"
	"github.com/Jumpst3r/amberglow/backend/tracing"
	"github.com/Jumpst3r/amberglow/backend/workerwake"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/langchain-ai/langsmith-go"
	"github.com/langchain-ai/langsmith-go/shared"
)

// RegisterRoutes adds conversation endpoints to the given router group.
// The rateLimiter middleware is applied to write endpoints that trigger LLM calls.
func RegisterRoutes(r *gin.RouterGroup, rateLimiter gin.HandlerFunc) {
	r.POST("/conversation", rateLimiter, createHandler)
	r.POST("/conversation/stream", rateLimiter, streamHandler)
	r.GET("/conversation/:id", getHandler)
	r.GET("/conversations", listHandler)
	r.PATCH("/conversation/:id", renameHandler)
	r.DELETE("/conversation/:id", deleteHandler)
	r.DELETE("/conversations", bulkDeleteHandler)
	// Each rating may call LangSmith with the operator's key.
	r.POST("/conversation/:id/feedback", middleware.RateLimiter(middleware.WriteLimit()), feedbackHandler)
	r.POST("/conversation/:id/cancel", cancelHandler)
	r.POST("/conversation/:id/answer-now", answerNowHandler)
}

type createRequest struct {
	Query        string   `json:"query" binding:"required"`
	Collections  []string `json:"collections"`
	CollectionID string   `json:"collection_id,omitempty"`
	// PreviousQuery and PreviousTLDR are the previous turn as the client
	// saw it. With ParentID the server reads the thread itself (loadHistory)
	// and these are only the fallback.
	PreviousQuery string `json:"previous_query,omitempty"`
	PreviousTLDR  string `json:"previous_tldr,omitempty"`
	ParentID      string `json:"parent_id,omitempty"`
	DocID         string `json:"doc_id,omitempty"`
	// DocIDs scopes the chat to a hand-picked set of the caller's own papers,
	// on its own or alongside Collections (the scope is their union).
	DocIDs []string `json:"doc_ids,omitempty"`
	// SelfCritique enables the more expensive answer generation: a draft, a
	// review against the sources, and a revision when the review asks for one.
	SelfCritique bool `json:"self_critique,omitempty"`
	// Research asks for the question to be researched (Research deeper):
	// several searches and, where the reader allows it, OpenAlex, whatever
	// the first search finds.
	Research bool `json:"research,omitempty"`
	// About is what a follow-up is about when the reader pointed at it: a
	// passage of an earlier answer, or a figure or table (about.go).
	About *aboutRequest `json:"about,omitempty"`
}

type Source struct {
	DocID          string  `json:"doc_id"`
	FileName       string  `json:"file_name"`
	Page           int     `json:"page"`
	SectionHeading string  `json:"section_heading,omitempty"`
	Text           string  `json:"text"`
	Score          float32 `json:"score"`
	Authors        string  `json:"authors,omitempty"`
	Description    string  `json:"description,omitempty"`
	Version        string  `json:"version,omitempty"`
	// ChunkIndex is the position of this chunk within its document, used for
	// neighbor-chunk expansion at answer-generation time. It is stored with
	// the conversation so a follow-up can reuse the passage (history.go);
	// sources saved before it was stored decode it as unknown (-1).
	ChunkIndex int `json:"chunk_index"`
	// External marks a paper research found outside the library
	// (external.go): DocID is "external:<doi>", Text is its abstract, Page
	// and ChunkIndex carry nothing, and DOI, Venue and URL describe it.
	External bool   `json:"external,omitempty"`
	DOI      string `json:"doi,omitempty"`
	Venue    string `json:"venue,omitempty"`
	URL      string `json:"url,omitempty"`
	// Role is the part of its paper the passage comes from: "body",
	// "related_work", "references" or "front_matter" ("" = unknown);
	// set by retrieval (see source_role.go).
	Role string `json:"role,omitempty"`
	// Figure is set on a source that is a figure or table of its paper
	// (figures.go): Text is its caption and, for a table, its cells.
	Figure *SourceFigure `json:"figure,omitempty"`
	// retrievalScore is the passage's best text-vector cosine similarity
	// to any of the question's search variants, set by the library search
	// (multiQuerySearchFiltered); 0 when unknown (a lead chunk, a passage
	// from another search, one decoded from a saved conversation). The
	// evidence gate reads it when the rerank failed (assessEvidence).
	retrievalScore float32
}

// CollectionScope is the collection filter for one request, resolved against
// the collection tree.
//
// IDs is the subtree retrieval filters on — every selected collection plus
// everything nested under it, since a chat scoped to a parent has to reach its
// descendants. Names is what the prompt says the answer was scoped to, and
// doubles as the fallback rag.CollectionFilter matches against the older
// collection-name payload, so a collection with no row of its own still scopes
// a chat.
//
// DocIDs adds hand-picked papers to the scope, and DocTitles names them for
// the prompt the way Names does collections.
type CollectionScope struct {
	IDs []string
	// RootIDs are the collections that were picked, without their subtrees:
	// what the admin console groups answers by.
	RootIDs   []string
	Names     []string
	DocIDs    []string
	DocTitles []string
}

// Empty reports whether the scope filters anything out.
func (s CollectionScope) Empty() bool {
	return len(s.IDs) == 0 && len(s.Names) == 0 && len(s.DocIDs) == 0
}

// Filter is the scope as retrieval takes it.
func (s CollectionScope) Filter() rag.CollectionFilter {
	return rag.CollectionFilter{IDs: s.IDs, Paths: s.Names, DocIDs: s.DocIDs}
}

// PromptContext describes the scope for query rewriting: which collections
// and papers the reader pointed the question at.
func (s CollectionScope) PromptContext() string {
	var parts []string
	if len(s.Names) > 0 {
		parts = append(parts, "Collection: "+strings.Join(s.Names, ", "))
	}
	if len(s.DocTitles) > 0 {
		parts = append(parts, "Papers: "+strings.Join(s.DocTitles, "; "))
	}
	return strings.Join(parts, "\n")
}

// maxScopedDocs bounds a hand-picked paper set. Past this a reader is better
// served by a collection, and the filter stays a reasonable size.
const maxScopedDocs = 200

// errScopeMixesOwners is returned when hand-picked papers are combined with a
// collection someone else shared: their chunks are indexed under different
// owners, so one search cannot reach both.
var errScopeMixesOwners = errors.New("papers cannot be combined with a shared collection")

// ResolveDocScope verifies that every requested paper belongs to the caller
// and returns them as a scope. A paper that is missing, trashed or someone
// else's fails the whole request rather than being dropped: dropping it would
// widen nothing, but would answer from fewer papers than the reader chose
// without saying so.
func ResolveDocScope(userID string, docIDs []string) (CollectionScope, error) {
	ids := dedupeStrings(docIDs)
	if len(ids) > maxScopedDocs {
		return CollectionScope{}, fmt.Errorf("too many papers selected (max %d)", maxScopedDocs)
	}
	titles, err := db.OwnedDocumentTitles(userID, ids)
	if err != nil {
		return CollectionScope{}, fmt.Errorf("resolve papers: %w", err)
	}
	scope := CollectionScope{DocIDs: ids}
	for _, id := range ids {
		title, ok := titles[id]
		if !ok {
			return CollectionScope{}, fmt.Errorf("access denied")
		}
		scope.DocTitles = append(scope.DocTitles, title)
	}
	return scope, nil
}

func dedupeStrings(in []string) []string {
	seen := make(map[string]bool, len(in))
	out := make([]string, 0, len(in))
	for _, v := range in {
		v = strings.TrimSpace(v)
		if v == "" || seen[v] {
			continue
		}
		seen[v] = true
		out = append(out, v)
	}
	return out
}

// ResolveSearchScope determines the Qdrant user_id to use for search.
// If the caller is accessing a shared document or collection, this returns
// the owner's email (since chunks are indexed under the owner). It also
// verifies the caller has at least read access. For collection scope it
// returns the subtree filter to apply; otherwise the scope is empty.
func ResolveSearchScope(callerEmail, docID, collectionID string) (searchUserID string, scope CollectionScope, err error) {
	// Single-doc mode: the caller must be able to read the paper now, by the
	// rules every document route uses (db.DocumentAccess: trashed papers
	// refused, shares through any of its collections or their ancestors
	// honoured), and the search runs as the paper's uploader, whose library
	// its passages are indexed in. That is not always the owner of the
	// collection it is filed in: a collaborator with write access uploads
	// into someone else's collection.
	if docID != "" {
		owner, ok := db.ReadableDocumentOwner(callerEmail, docID)
		if !ok {
			return "", CollectionScope{}, fmt.Errorf("access denied")
		}
		return owner, CollectionScope{}, nil
	}

	// Collection-scoped mode: resolve the collection owner.
	if collectionID != "" {
		col, err := db.GetCollectionByID(collectionID)
		if err != nil || col == nil {
			return "", CollectionScope{}, fmt.Errorf("collection not found")
		}
		if col.OwnerID != callerEmail {
			ok, err := db.UserHasCollectionAccess(callerEmail, col.ID, "read")
			if err != nil || !ok {
				return "", CollectionScope{}, fmt.Errorf("access denied")
			}
		}
		ids, err := db.CollectionSubtreeIDs(col.ID)
		if err != nil {
			return "", CollectionScope{}, fmt.Errorf("resolve collection subtree: %w", err)
		}
		// The collection's full path, not its last level: that is what the
		// name fallback in the retrieval filter matches, and what the prompt
		// should call it.
		name := col.Name
		if path, perr := db.CollectionPath(col.ID); perr == nil && path != "" {
			name = path
		}
		// Use owner's email for Qdrant search and the collection's subtree for
		// filtering: sharing a parent shares everything under it, and a chat
		// scoped to it reads the same set.
		return col.OwnerID, CollectionScope{IDs: ids, RootIDs: []string{col.ID}, Names: []string{name}}, nil
	}

	return callerEmail, CollectionScope{}, nil
}

// ResolveOwnCollectionScope turns the collection paths a caller picked in their
// own library into a subtree filter.
//
// A name that resolves to no collection is kept rather than dropped: it can
// still match chunks by name, and dropping every requested name would empty
// the scope and quietly answer from the whole library — the one outcome a
// reader who scoped their question did not ask for.
func ResolveOwnCollectionScope(userID string, names []string) CollectionScope {
	var scope CollectionScope
	for _, name := range names {
		scope.Names = append(scope.Names, name)
		col, err := db.ResolveCollectionPath(userID, name)
		if err != nil || col == nil {
			continue
		}
		ids, err := db.CollectionSubtreeIDs(col.ID)
		if err != nil {
			continue
		}
		scope.IDs = append(scope.IDs, ids...)
		scope.RootIDs = append(scope.RootIDs, col.ID)
	}
	return scope
}

func resolveSearchUserID(callerEmail string, req *createRequest) (string, CollectionScope, error) {
	searchUserID, scope, err := ResolveSearchScope(callerEmail, req.DocID, req.CollectionID)
	if err != nil {
		return "", CollectionScope{}, err
	}
	if scope.Empty() && len(req.Collections) > 0 {
		scope = ResolveOwnCollectionScope(callerEmail, req.Collections)
	}
	if len(req.DocIDs) > 0 && req.DocID == "" {
		if searchUserID != callerEmail {
			return "", CollectionScope{}, errScopeMixesOwners
		}
		docs, err := ResolveDocScope(callerEmail, req.DocIDs)
		if err != nil {
			return "", CollectionScope{}, err
		}
		scope.DocIDs = docs.DocIDs
		scope.DocTitles = docs.DocTitles
	}
	return searchUserID, scope, nil
}

type createResponse struct {
	ID    string `json:"id"`
	Query string `json:"query"`
	// Status distinguishes a grounded answer from a server-generated policy or
	// evidence response ("grounded", "out_of_scope", ...). Clients that ignore
	// it still render StructuredAnswer.
	Status string `json:"status,omitempty"`
	// About is what the question was asked about, when the reader pointed
	// at it.
	About            *About   `json:"about,omitempty"`
	RewrittenQuery   string   `json:"rewritten_query,omitempty"`
	Answer           string   `json:"answer,omitempty"`
	StructuredAnswer string   `json:"structured_answer,omitempty"`
	Sources          []Source `json:"sources,omitempty"`
	TraceID          string   `json:"trace_id,omitempty"`
	Error            string   `json:"error,omitempty"`
	Message          string   `json:"message,omitempty"`
	// Timings is the wall time of each pipeline stage in milliseconds, sent
	// with the streamed "done" event (never stored).
	Timings map[string]int64 `json:"timings,omitempty"`
	// Stats is the answer's retrieval/citation/usage summary ("stats for
	// nerds"), sent with the streamed "done" event and stored.
	Stats *AnswerStats `json:"stats,omitempty"`
}

func streamHandler(c *gin.Context) {
	user := middleware.GetUser(c)
	if user == nil {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "authentication required"})
		return
	}

	var req createRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "query is required"})
		return
	}

	// Resolve the search owner (the collection owner for shared scopes) before
	// any SSE header is written, so a refusal reaches the client as a status
	// rather than inside an open event stream.
	searchUserID, scope, resolveErr := resolveSearchUserID(user.Email, &req)
	if resolveErr != nil {
		c.JSON(http.StatusForbidden, gin.H{"error": resolveErr.Error()})
		return
	}
	about, status, aboutErr := resolveAbout(c.Request.Context(), user.Email, &req)
	if aboutErr != nil {
		c.JSON(status, gin.H{"error": aboutErr.Error()})
		return
	}
	if !conversationFits(c, user.Email) {
		return
	}

	id := uuid.New().String()

	flusher, ok := c.Writer.(http.Flusher)
	if !ok {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "streaming not supported"})
		return
	}

	c.Writer.Header().Set("Content-Type", "text/event-stream")
	c.Writer.Header().Set("Cache-Control", "no-cache")
	c.Writer.Header().Set("Connection", "keep-alive")
	c.Writer.Header().Set("X-Accel-Buffering", "no")
	// Force the status line + headers out immediately so the client sees the
	// 200 response and can start reading the body stream.
	c.Writer.WriteHeaderNow()
	flusher.Flush()

	// The pipeline outlives the request. A reader who opens another page
	// mid-answer drops the connection, but the answer is still generated and
	// saved, so it is waiting in their history; only Stop (cancelHandler) or
	// pipelineTimeout ends it early.
	pipeCtx, cancelPipe := context.WithTimeout(context.WithoutCancel(c.Request.Context()), pipelineTimeout)
	defer cancelPipe()
	researchStop := registerRunning(id, user.Email, cancelPipe)
	defer unregisterRunning(id)
	clientCtx := c.Request.Context()

	// Mutex-protected emit to serialize concurrent writes from streaming
	// stages. Writes stop once the client has gone or the handler returned;
	// the pipeline carries on regardless.
	var mu sync.Mutex
	streamDone := false
	timer := newStageTimer()
	emit := func(ev SSEEvent) {
		mu.Lock()
		defer mu.Unlock()
		timer.observe(ev)
		if streamDone || clientCtx.Err() != nil {
			return
		}
		fmt.Fprintf(c.Writer, "event: %s\ndata: %s\n\n", ev.Event, ev.Data)
		flusher.Flush()
	}

	// The conversation id up front, so a client that leaves before "done"
	// can still find the answer once it is saved.
	startedData, _ := json.Marshal(map[string]string{"id": id})
	emit(SSEEvent{Event: "started", Data: string(startedData)})

	// Wake Qdrant (a deployment may scale it to zero) while the pipeline
	// rewrites and embeds the query, hiding most of a cold start. If it has not
	// answered shortly, tell the reader the index is waking rather than leave
	// an unexplained wait.
	qdrantUp := workerwake.WarmQdrant()
	go func() {
		defer logging.Recover(clientCtx, "conversation.streamHandler")
		select {
		case <-qdrantUp:
			return
		case <-pipeCtx.Done():
			return
		case <-time.After(warmingNotice):
		}
		emitStage(emit, "warming", "running")
		select {
		case <-qdrantUp:
		case <-pipeCtx.Done():
		}
		emitStage(emit, "warming", "done")
	}()

	// A reverse proxy may drop a response that sends nothing for a while (100 s
	// is a common limit), and a self-critique draft is generated without
	// streaming, so a long answer can go quiet that long before its first
	// token. An SSE comment every sseHeartbeat keeps the connection alive;
	// clients skip blocks that carry no event.
	stopHeartbeat := make(chan struct{})
	defer func() {
		// Under mu, so a tick already past the select cannot write to the
		// response after the handler has returned it to gin.
		mu.Lock()
		streamDone = true
		mu.Unlock()
		close(stopHeartbeat)
	}()
	go func() {
		defer logging.Recover(clientCtx, "conversation.streamHandler")
		t := time.NewTicker(sseHeartbeat)
		defer t.Stop()
		for {
			select {
			case <-stopHeartbeat:
				return
			case <-clientCtx.Done():
				return
			case <-t.C:
				mu.Lock()
				if !streamDone {
					fmt.Fprint(c.Writer, ": ping\n\n")
					flusher.Flush()
				}
				mu.Unlock()
			}
		}
	}()

	operation := "conversation"
	if req.DocID != "" {
		operation = "paper_chat"
	}
	usageCtx := aiusage.WithAttribution(pipeCtx, user.Email, operation, id)
	// Both sides of a shared query have to have agreed before any of it is
	// traced: the reader, whose question and answer these are, and the owner
	// of the library being searched, whose papers supply the passages. For a
	// query against the reader's own library they are the same account.
	usageCtx = tracing.WithContentConsent(usageCtx, db.TraceContentConsent(user.Email, searchUserID), user.Email, searchUserID)
	usageCtx, tally := aiusage.WithTally(usageCtx)
	usageCtx, stats := withStats(usageCtx)
	stats.recordScope(req.DocID, scope)
	start := time.Now()
	// The earlier turns of the thread, read from the database when the client
	// names the conversation it follows up. The client may name any turn of
	// it; the thread is named by, and the follow-up saved under, its first.
	hist := loadHistory(usageCtx, user.Email, req.ParentID, req.PreviousQuery, req.PreviousTLDR)
	hist.About = about
	root := threadRoot(usageCtx, user.Email, req.ParentID)
	usageCtx = withThread(usageCtx, root)
	var result *createResponse
	var err error
	// A few short papers are read whole instead of searched; if they cannot
	// be loaded, retrieval answers instead.
	if docs := fullContextDocs(req.DocID, scope); docs != nil {
		result, err = RunPipelineFullContextStream(usageCtx, id, req.Query, searchUserID, docs, hist, req.SelfCritique, emit)
		if errors.Is(err, errFullContextUnavailable) {
			result, err = nil, nil
		}
	}
	if result == nil && err == nil {
		if req.DocID != "" {
			result, err = RunPipelineSingleDocStream(usageCtx, id, req.Query, searchUserID, req.DocID, hist, req.SelfCritique, emit)
		} else {
			result, err = RunPipelineStream(usageCtx, id, req.Query, searchUserID, scope, hist, req.SelfCritique, requestResearchSettings(clientCtx, user.Email, req.Research, researchStop), emit)
		}
	}
	durationMs := int(time.Since(start).Milliseconds())

	if err != nil {
		if pipeCtx.Err() != nil && errors.Is(context.Cause(pipeCtx), context.Canceled) {
			// Stopped by the reader: nothing to report or save.
			logging.Ctx(clientCtx).Infof("[conversation %s] cancelled by user after %dms", id, durationMs)
			return
		}
		body := map[string]string{
			"id": id, "query": req.Query,
			"error": "llm_error", "message": "An error occurred while processing your query.",
		}
		if errors.Is(err, aiusage.ErrAICreditsExhausted) {
			// Let in with credits left, then run out partway through.
			body["error"], body["message"] = middleware.AICreditsExhaustedCode, db.AICreditsRefusalMessage(err)
			body["resets_at"] = db.AICreditsResetAt()
		}
		if errors.Is(err, aiusage.ErrAICreditsUnavailable) {
			body["error"], body["message"] = middleware.AICreditsUnavailableCode, db.AICreditsUnavailableMessage
		}
		errData, _ := json.Marshal(body)
		emit(SSEEvent{Event: "error", Data: string(errData)})
		return
	}

	// Under mu: the warming goroutine may still be emitting stage events.
	mu.Lock()
	result.Timings = timer.summary()
	offsets := timer.offsets()
	mu.Unlock()
	stats.finish(result.Timings, offsets, tally, len(result.Sources))
	result.Stats = stats
	result.About = about.response()
	doneData, _ := json.Marshal(result)
	emit(SSEEvent{Event: "done", Data: string(doneData)})

	sourcesJSON, err := json.Marshal(result.Sources)
	if err != nil {
		logging.Ctx(clientCtx).Errorf("[conversation %s] failed to marshal sources: %v", id, err)
		sourcesJSON = []byte("[]")
	}
	conv := &db.Conversation{
		ID:                   id,
		UserEmail:            user.Email,
		Query:                req.Query,
		RewrittenQuery:       result.RewrittenQuery,
		StructuredAnswer:     result.StructuredAnswer,
		Sources:              sourcesJSON,
		TraceID:              result.TraceID,
		DurationMs:           durationMs,
		ParentConversationID: root,
		About:                about.json(),
	}
	if statsJSON, err := json.Marshal(stats); err == nil {
		conv.Stats = statsJSON
	}
	if err := db.InsertConversation(conv); err != nil {
		logging.Ctx(clientCtx).Errorf("[conversation %s] failed to persist: %v", id, err)
	}

	logging.Ctx(clientCtx).Infof("[conversation %s] stream complete, trace_id=%s, duration=%dms, stages=%s", id, result.TraceID, durationMs, timer.String())
}

// conversationFits refuses a new conversation, with the storage-limit
// refusal, when the reader's account is over its storage limit: a saved
// conversation is stored data that counts against it. A usage read that
// fails lets the question through; one conversation is small.
func conversationFits(c *gin.Context, userID string) bool {
	err := db.CheckStorageHeadroom(userID, 0)
	var limitErr *db.StorageLimitError
	if errors.As(err, &limitErr) {
		c.JSON(http.StatusRequestEntityTooLarge, limitErr.ResponseBody())
		return false
	}
	if err != nil {
		logging.Ctx(c.Request.Context()).Warnf("conversation: storage check for %s: %v", logsafe.User(userID), err)
	}
	return true
}

// sseHeartbeat is how often a quiet conversation stream sends a keep-alive
// comment: well inside a typical proxy's 100 s idle-response limit.
const sseHeartbeat = 20 * time.Second

func createHandler(c *gin.Context) {
	user := middleware.GetUser(c)
	if user == nil {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "authentication required"})
		return
	}

	var req createRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "query is required"})
		return
	}

	id := uuid.New().String()

	searchUserID, scope, resolveErr := resolveSearchUserID(user.Email, &req)
	if resolveErr != nil {
		c.JSON(http.StatusForbidden, gin.H{"error": resolveErr.Error()})
		return
	}
	about, status, aboutErr := resolveAbout(c.Request.Context(), user.Email, &req)
	if aboutErr != nil {
		c.JSON(status, gin.H{"error": aboutErr.Error()})
		return
	}
	if !conversationFits(c, user.Email) {
		return
	}
	// Wake Qdrant while the pipeline rewrites and embeds the query.
	workerwake.WarmQdrant()

	operation := "conversation"
	if req.DocID != "" {
		operation = "paper_chat"
	}
	usageCtx := aiusage.WithAttribution(c.Request.Context(), user.Email, operation, id)
	// Both sides of a shared query have to have agreed before any of it is
	// traced: the reader, whose question and answer these are, and the owner
	// of the library being searched, whose papers supply the passages. For a
	// query against the reader's own library they are the same account.
	usageCtx = tracing.WithContentConsent(usageCtx, db.TraceContentConsent(user.Email, searchUserID), user.Email, searchUserID)
	start := time.Now()
	hist := loadHistory(usageCtx, user.Email, req.ParentID, req.PreviousQuery, req.PreviousTLDR)
	hist.About = about
	root := threadRoot(usageCtx, user.Email, req.ParentID)
	usageCtx = withThread(usageCtx, root)
	var result *createResponse
	var err error
	if docs := fullContextDocs(req.DocID, scope); docs != nil {
		result, err = RunPipelineFullContextStream(usageCtx, id, req.Query, searchUserID, docs, hist, req.SelfCritique, func(SSEEvent) {})
		if errors.Is(err, errFullContextUnavailable) {
			result, err = nil, nil
		}
	}
	if result == nil && err == nil {
		if req.DocID != "" {
			result, err = RunPipelineSingleDoc(usageCtx, id, req.Query, searchUserID, req.DocID, hist, req.SelfCritique)
		} else {
			result, err = RunPipeline(usageCtx, id, req.Query, searchUserID, scope, hist, req.SelfCritique)
		}
	}
	durationMs := int(time.Since(start).Milliseconds())
	if errors.Is(err, aiusage.ErrAICreditsExhausted) {
		// Let in with credits left, then run out partway through.
		c.JSON(http.StatusTooManyRequests, middleware.AICreditsRefusalBody(err))
		return
	}
	if errors.Is(err, aiusage.ErrAICreditsUnavailable) {
		c.JSON(http.StatusServiceUnavailable, middleware.AICreditsUnavailableBody())
		return
	}
	if err != nil {
		_ = c.Error(err)
		c.JSON(http.StatusInternalServerError, createResponse{
			ID:      id,
			Query:   req.Query,
			Error:   "llm_error",
			Message: "An error occurred while processing your query.",
		})
		return
	}

	logging.Ctx(usageCtx).Infof("[conversation %s] trace_id=%s", id, result.TraceID)
	result.About = about.response()

	sourcesJSON, err := json.Marshal(result.Sources)
	if err != nil {
		logging.Ctx(usageCtx).Errorf("[conversation %s] failed to marshal sources: %v", id, err)
		sourcesJSON = []byte("[]")
	}
	conv := &db.Conversation{
		ID:                   id,
		UserEmail:            user.Email,
		Query:                req.Query,
		RewrittenQuery:       result.RewrittenQuery,
		Answer:               result.Answer,
		StructuredAnswer:     result.StructuredAnswer,
		Sources:              sourcesJSON,
		TraceID:              result.TraceID,
		DurationMs:           durationMs,
		ParentConversationID: root,
		About:                about.json(),
	}
	if err := db.InsertConversation(conv); err != nil {
		logging.Ctx(usageCtx).Errorf("[conversation %s] failed to persist: %v", id, err)
	}

	c.JSON(http.StatusOK, result)
}

func getHandler(c *gin.Context) {
	user := middleware.GetUser(c)
	if user == nil {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "authentication required"})
		return
	}

	id := c.Param("id")
	conv, err := db.GetConversation(id)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "conversation not found"})
		return
	}
	if conv.UserEmail != user.Email && user.Role != "admin" {
		c.JSON(http.StatusForbidden, gin.H{"error": "access denied"})
		return
	}
	out := conversationWithFollowUps{Conversation: conv}
	if conv.ParentConversationID == "" {
		followUps, err := db.ListFollowUps(conv.ID)
		if err != nil {
			// The answer itself is still worth showing.
			logging.Ctx(c.Request.Context()).Warnf("[conversation %s] listing follow-ups failed: %v", id, err)
		}
		out.FollowUps = followUps
	}
	c.JSON(http.StatusOK, out)
}

// conversationWithFollowUps is a saved conversation with the follow-ups asked
// under it, so a reload shows the whole thread and not only its first answer.
type conversationWithFollowUps struct {
	*db.Conversation
	FollowUps []db.Conversation `json:"follow_ups,omitempty"`
}

func renameHandler(c *gin.Context) {
	user := middleware.GetUser(c)
	if user == nil {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "authentication required"})
		return
	}

	id := c.Param("id")
	conv, err := db.GetConversation(id)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "conversation not found"})
		return
	}
	if conv.UserEmail != user.Email && user.Role != "admin" {
		c.JSON(http.StatusForbidden, gin.H{"error": "access denied"})
		return
	}

	var req struct {
		Query string `json:"query" binding:"required"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "query is required"})
		return
	}

	if err := db.RenameConversation(id, req.Query); err != nil {
		logging.Ctx(c.Request.Context()).Errorf("[conversation %s] failed to rename: %v", id, err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to rename conversation"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"status": "ok"})
}

func deleteHandler(c *gin.Context) {
	user := middleware.GetUser(c)
	if user == nil {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "authentication required"})
		return
	}

	id := c.Param("id")
	conv, err := db.GetConversation(id)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "conversation not found"})
		return
	}
	if conv.UserEmail != user.Email && user.Role != "admin" {
		c.JSON(http.StatusForbidden, gin.H{"error": "access denied"})
		return
	}

	if err := db.DeleteConversation(id); err != nil {
		logging.Ctx(c.Request.Context()).Errorf("[conversation %s] failed to delete: %v", id, err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to delete conversation"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"status": "deleted"})
}

func bulkDeleteHandler(c *gin.Context) {
	user := middleware.GetUser(c)
	if user == nil {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "authentication required"})
		return
	}

	var req struct {
		IDs []string `json:"ids" binding:"required"`
	}
	if err := c.ShouldBindJSON(&req); err != nil || len(req.IDs) == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "ids is required"})
		return
	}

	deleted, err := db.DeleteConversationsByUser(req.IDs, user.Email)
	if err != nil {
		logging.Ctx(c.Request.Context()).Errorf("bulk delete error: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to delete conversations"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"deleted": deleted})
}

func listHandler(c *gin.Context) {
	user := middleware.GetUser(c)
	if user == nil {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "authentication required"})
		return
	}

	convos, err := db.ListConversationsByUser(user.Email)
	if err != nil {
		logging.Ctx(c.Request.Context()).Errorf("list conversations error: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to list conversations"})
		return
	}
	if convos == nil {
		convos = []db.ConversationSummary{}
	}
	c.JSON(http.StatusOK, convos)
}

type feedbackRequest struct {
	Score string `json:"score" binding:"required"`
}

var scoreMap = map[string]float64{
	"excellent": 1.0,
	"good":      0.75,
	"okay":      0.5,
	"poor":      0.25,
	"bad":       0.0,
}

func feedbackHandler(c *gin.Context) {
	user := middleware.GetUser(c)
	if user == nil {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "authentication required"})
		return
	}

	id := c.Param("id")
	conv, err := db.GetConversation(id)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "conversation not found"})
		return
	}
	if conv.UserEmail != user.Email && user.Role != "admin" {
		c.JSON(http.StatusForbidden, gin.H{"error": "access denied"})
		return
	}

	var req feedbackRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "score is required"})
		return
	}

	numericScore, ok := scoreMap[req.Score]
	if !ok {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid score value"})
		return
	}

	// Kept locally first, so the admin console can report ratings whether or
	// not LangSmith is configured for this deployment.
	if err := db.SetConversationFeedback(id, req.Score); err != nil {
		logging.Ctx(c.Request.Context()).Errorf("[conversation %s] storing feedback: %v", id, err)
	}

	// Only the operator's own activity goes to LangSmith (package tracing):
	// answers stored before that rule reached their trace ids may carry one
	// for an account that is not an admin, so it is checked again here.
	exported := tracing.ExportAllowed(tracing.WithExportAccounts(c.Request.Context(), user.Email, conv.UserEmail))
	if conv.TraceID == "" || !exported {
		// Nothing to forward to; the rating is stored.
		c.JSON(http.StatusOK, gin.H{"status": "ok"})
		return
	}

	logging.Ctx(c.Request.Context()).Infof("[conversation %s] submitting feedback to LangSmith (trace_id=%s, score=%s)", id, conv.TraceID, req.Score)
	if err := sendFeedback(c.Request.Context(), conv.TraceID, "user_feedback_overall", numericScore, req.Score); err != nil {
		logging.Ctx(c.Request.Context()).Errorf("[conversation %s] failed to send overall feedback to LangSmith: %v", id, err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to submit feedback"})
		return
	}

	c.JSON(http.StatusOK, gin.H{"status": "ok"})
}

// ratingCategories defines the ordered categorical levels for emoji-based ratings.
var ratingCategories = []langsmith.FeedbackCreateSchemaFeedbackConfigCategoryParam{
	{Value: langsmith.F(1.0), Label: langsmith.F("Excellent")},
	{Value: langsmith.F(0.75), Label: langsmith.F("Good")},
	{Value: langsmith.F(0.5), Label: langsmith.F("Okay")},
	{Value: langsmith.F(0.25), Label: langsmith.F("Poor")},
	{Value: langsmith.F(0.0), Label: langsmith.F("Bad")},
}

// sendFeedback sends a rating to LangSmith; a variable so tests send none.
var sendFeedback = sendLangSmithFeedback

func sendLangSmithFeedback(ctx context.Context, traceID string, key string, score float64, value string) error {
	client := langsmith.NewClient()
	_, err := client.Feedback.New(ctx, langsmith.FeedbackNewParams{
		FeedbackCreateSchema: langsmith.FeedbackCreateSchemaParam{
			Key:   langsmith.F(key),
			RunID: langsmith.F(traceID),
			Score: langsmith.F[langsmith.FeedbackCreateSchemaScoreUnionParam](shared.UnionFloat(score)),
			Value: langsmith.F[langsmith.FeedbackCreateSchemaValueUnionParam](shared.UnionString(value)),
			FeedbackConfig: langsmith.F(langsmith.FeedbackCreateSchemaFeedbackConfigParam{
				Type:       langsmith.F(langsmith.FeedbackCreateSchemaFeedbackConfigTypeCategorical),
				Categories: langsmith.F(ratingCategories),
			}),
			FeedbackSource: langsmith.F[langsmith.FeedbackCreateSchemaFeedbackSourceUnionParam](langsmith.APIFeedbackSourceParam{
				Type: langsmith.F(langsmith.APIFeedbackSourceTypeAPI),
			}),
		},
	})
	return err
}

// requestResearchSettings is what research may do for this reader: run at
// all when the install allows it, and search OpenAlex unless they turned the
// OpenAlex integration, or research's use of it, off (or their settings
// cannot be read).
//
// The setting is read in the background, alongside planning, and waited for
// only when research first asks for it.
func requestResearchSettings(ctx context.Context, email string, requested bool, stop <-chan struct{}) researchSettings {
	rs := researchSettings{enabled: researchModeEnabled(), requested: requested, stop: stop}
	if !rs.enabled {
		return rs
	}
	done := make(chan bool, 1)
	go func() {
		allowed, err := db.ResearchMaySearchOpenAlex(email)
		if err != nil {
			logging.Ctx(ctx).Warnf("[research] reading integration settings failed (library only): %v", err)
		}
		done <- err == nil && allowed
	}()
	var once sync.Once
	var allowed bool
	rs.lookup = func() bool {
		once.Do(func() { allowed = <-done })
		return allowed
	}
	return rs
}
