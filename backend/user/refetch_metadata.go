package user

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/logging"
	"github.com/Jumpst3r/amberglow/backend/logsafe"
	"github.com/Jumpst3r/amberglow/backend/middleware"
	"github.com/Jumpst3r/amberglow/backend/rag"
	"github.com/Jumpst3r/amberglow/backend/reqlog"
)

// metadataStep is one row in the refetch modal: a single upstream API call for a
// particular piece of metadata. The frontend keys rows by Key and updates them
// in place as the status transitions pending → querying → ok/empty/error/skipped.
type metadataStep struct {
	Key    string `json:"key"`    // stable id, e.g. "cited_by:openalex"
	Group  string `json:"group"`  // "references" | "cited_by" | "citing_papers"
	Label  string `json:"label"`  // human group label, e.g. "Citation count"
	Source string `json:"source"` // upstream API, e.g. "OpenCitations"
	Status string `json:"status"` // pending | querying | ok | empty | error | skipped
	Detail string `json:"detail"` // short human explanation of the result
	Count  int    `json:"count"`  // number of useful records returned, when applicable
}

const (
	stepPending  = "pending"
	stepQuerying = "querying"
	stepOK       = "ok"
	stepEmpty    = "empty"
	stepError    = "error"
	stepSkipped  = "skipped"
)

// Step keys — kept in one place so the plan and the updates stay in sync.
const (
	keyRefsOC    = "references:opencitations"
	keyRefsOA    = "references:openalex"
	keyCitedByOC = "cited_by:opencitations"
	keyCitedByOA = "cited_by:openalex"
	keyCitingOC  = "citing_papers:opencitations"
	keyCitingOA  = "citing_papers:openalex"
)

// citationsRefreshInterval is the minimum time between citation-metadata
// refreshes for a single document. A manual refetch that arrives sooner is
// rejected so we don't repeatedly hammer the upstream APIs for data that
// changes slowly.
const citationsRefreshInterval = 24 * time.Hour

// CitationsFresh reports whether a document's citation metadata was refreshed
// within the per-paper throttle window, so a bulk job can skip it the way the
// manual refetch does.
func CitationsFresh(refreshedAt *time.Time) bool {
	return refreshedAt != nil && time.Now().Before(refreshedAt.Add(citationsRefreshInterval))
}

// refetchMetadataHandler re-pulls a single document's references, global cited-by
// count, and citing-papers list from the upstream APIs, streaming step-by-step
// progress over SSE so the UI can show which API is being queried and which
// returned something useful. It honours the user's per-source opt-outs and, like
// the background jobs, queries OpenCitations and OpenAlex for every group and
// merges what they return — the two indexes cover different corpora, so a union
// beats either alone. Each cache is only overwritten when the refetch yields a
// non-empty result, so a transient miss never wipes good data.
func refetchMetadataHandler(c *gin.Context) {
	u := middleware.GetUser(c)
	docID := c.Param("id")

	// A refetch rewrites the paper's citation data, so it takes the right to
	// edit the paper: its owner or a collaborator with write access. A reader
	// is told it is not theirs to change; a stranger that it does not exist.
	access := checkDocAccess(u.Email, docID)
	if access == "" {
		c.JSON(http.StatusNotFound, gin.H{"error": "document not found"})
		return
	}
	if !canWriteDocument(access) {
		c.JSON(http.StatusForbidden, gin.H{"error": "write access required"})
		return
	}
	doc, err := db.GetDocument(docID)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "document not found"})
		return
	}

	flusher, ok := c.Writer.(http.Flusher)
	if !ok {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "streaming not supported"})
		return
	}
	c.Writer.Header().Set("Content-Type", "text/event-stream")
	c.Writer.Header().Set("Cache-Control", "no-cache")
	c.Writer.Header().Set("Connection", "keep-alive")
	c.Writer.Header().Set("X-Accel-Buffering", "no")
	c.Writer.WriteHeaderNow()
	flusher.Flush()

	send := func(event string, payload any) {
		data, err := json.Marshal(payload)
		if err != nil {
			return
		}
		fmt.Fprintf(c.Writer, "event: %s\ndata: %s\n\n", event, data)
		flusher.Flush()
	}

	// Resolve source opt-outs (OpenCitations / OpenAlex). Crossref/DBLP are not
	// involved in citation data, so their prefs are ignored here. The paper
	// is the owner's, so their opt-outs apply whoever asks, and so do the
	// caller's own.
	useOC, useOA := citationSourcesAllowed(doc.UserID, u.Email)

	// Announce the full checklist up-front so the modal renders every row (even
	// the ones that will be skipped) before any network call starts.
	plan := []metadataStep{
		{Key: keyRefsOC, Group: "references", Label: "References", Source: "OpenCitations", Status: stepPending},
		{Key: keyRefsOA, Group: "references", Label: "References", Source: "OpenAlex", Status: stepPending},
		{Key: keyCitedByOC, Group: "cited_by", Label: "Citation count", Source: "OpenCitations", Status: stepPending},
		{Key: keyCitedByOA, Group: "cited_by", Label: "Citation count", Source: "OpenAlex", Status: stepPending},
		{Key: keyCitingOC, Group: "citing_papers", Label: "Citing papers", Source: "OpenCitations", Status: stepPending},
		{Key: keyCitingOA, Group: "citing_papers", Label: "Citing papers", Source: "OpenAlex", Status: stepPending},
	}
	send("plan", gin.H{"steps": plan, "doi": doc.DOI})

	step := func(key, status, detail string, count int) {
		send("step", metadataStep{Key: key, Status: status, Detail: detail, Count: count})
	}

	// No DOI → nothing the citation APIs can match on.
	if doc.DOI == "" {
		for _, p := range plan {
			step(p.Key, stepSkipped, "Document has no DOI", 0)
		}
		send("done", gin.H{"refreshed": false, "message": "This document has no DOI, so citation data cannot be fetched."})
		return
	}

	// Per-paper 24h throttle: skip the upstream calls when this document was
	// refreshed within the window, so opening a paper repeatedly doesn't re-hit
	// the citation APIs for data that barely changes.
	if doc.CitationsRefreshedAt != nil {
		if next := doc.CitationsRefreshedAt.Add(citationsRefreshInterval); time.Now().Before(next) {
			wait := time.Until(next)
			detail := fmt.Sprintf("Refreshed %s ago", humanizeDuration(time.Since(*doc.CitationsRefreshedAt)))
			for _, p := range plan {
				step(p.Key, stepSkipped, detail, 0)
			}
			send("done", gin.H{
				"refreshed": false,
				"throttled": true,
				"message":   fmt.Sprintf("Citation data was refreshed less than 24h ago. It can be refreshed again in %s.", humanizeDuration(wait)),
			})
			return
		}
	}

	// Tag the context so every upstream OpenCitations/OpenAlex request issued for
	// this refetch is logged with the exact URL, scoped to this operation.
	ctx := reqlog.WithTag(c.Request.Context(), fmt.Sprintf("refetch-metadata user=%s doc=%s doi=%s", logsafe.User(u.Email), docID, doc.DOI))
	logging.Ctx(ctx).Infof("[refetch-metadata] start user=%s doc=%s doi=%s useOC=%v useOA=%v", logsafe.User(u.Email), docID, doc.DOI, useOC, useOA)
	refreshed := RefreshDocumentCitations(ctx, docID, doc.UserID, doc.DOI, useOC, useOA, step)

	logging.Ctx(ctx).Infof("[refetch-metadata] done user=%s doc=%s refreshed=%v", logsafe.User(u.Email), docID, refreshed)
	send("done", gin.H{"refreshed": refreshed})
}

// citationSourcesAllowed reports whether OpenCitations and OpenAlex may be
// queried on behalf of every one of userIDs: a source any of them has turned
// off stays off. An unreadable preference counts as off.
func citationSourcesAllowed(userIDs ...string) (useOC, useOA bool) {
	useOC, useOA = true, true
	seen := map[string]bool{}
	for _, id := range userIDs {
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		disableOC, _, _, disableOA, err := db.GetIntegrationPrefs(id)
		if err != nil {
			return false, false
		}
		useOC = useOC && !disableOC
		useOA = useOA && !disableOA
	}
	return useOC, useOA
}

// RefreshDocumentCitations re-pulls one document's references, cited-by count
// and citing papers from OpenCitations and OpenAlex and stores what came back,
// reporting each upstream call through step (which may be nil). It is the body
// of the manual refetch and of the admin-wide refresh, so both go through the
// same shared upstream rate limiters and the same keep-good-data-on-failure
// rules. The caller is responsible for the DOI check and the per-paper 24h
// throttle. It returns whether anything was written.
func RefreshDocumentCitations(ctx context.Context, docID, ownerEmail, doi string, useOC, useOA bool, step func(key, status, detail string, count int)) bool {
	if step == nil {
		step = func(string, string, string, int) {}
	}
	refreshed := false

	// contacted tracks whether at least one upstream call returned without error.
	// It gates the throttle stamp so a run where every API failed (outage, open
	// circuit breaker) doesn't lock the paper out of refreshes for 24h.
	contacted := false

	// ── References (OpenCitations + OpenAlex, merged) ────────────────────────
	// Both indexes are queried and their reference lists merged: neither is a
	// superset of the other, so a union is the only way to get a paper's full
	// bibliography. The stored rows are replaced only when the merge yields at
	// least one reference, so a transient outage never wipes a good list.
	if useOC {
		step(keyRefsOC, stepQuerying, "Fetching outgoing references…", 0)
	} else {
		step(keyRefsOC, stepSkipped, "OpenCitations disabled in settings", 0)
	}
	if useOA {
		step(keyRefsOA, stepQuerying, "Fetching outgoing references…", 0)
	} else {
		step(keyRefsOA, stepSkipped, "OpenAlex disabled in settings", 0)
	}
	if useOC || useOA {
		rctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
		refs, err := rag.RefetchCitations(rctx, docID, ownerEmail, doi, useOC, useOA)
		cancel()
		if err != nil {
			logging.Ctx(ctx).Errorf("[refetch-metadata] references doc %s: %v", docID, err)
		}
		reportSource(step, keyRefsOC, refs.OpenCitations, "references", "No references indexed")
		reportSource(step, keyRefsOA, refs.OpenAlex, "references", "No references indexed")
		if refs.AnySourceAnswered() {
			contacted = true
		}
		if refs.Stored > 0 {
			refreshed = true
		}
	}

	// ── Cited-by count (both sources, larger answer wins) ────────────────────
	// A source that answers 0 has answered: the paper is indexed and simply has
	// no incoming citations there. Only a source that failed is discounted, and
	// the count is persisted whenever at least one source answered — so a
	// transient failure leaves the previous count in place rather than zeroing it.
	if useOC {
		step(keyCitedByOC, stepQuerying, "Fetching citation count…", 0)
	} else {
		step(keyCitedByOC, stepSkipped, "OpenCitations disabled in settings", 0)
	}
	if useOA {
		step(keyCitedByOA, stepQuerying, "Fetching citation count…", 0)
	} else {
		step(keyCitedByOA, stepSkipped, "OpenAlex disabled in settings", 0)
	}
	if useOC || useOA {
		cctx, cancel := context.WithTimeout(ctx, 30*time.Second)
		counts := FetchCitationCountDetailed(cctx, doi, useOC, useOA)
		cancel()
		reportCount(step, keyCitedByOC, counts.OpenCitations)
		reportCount(step, keyCitedByOA, counts.OpenAlex)
		if counts.anySourceAnswered() {
			contacted = true
			if err := db.SetDocumentCitationCount(docID, counts.Best); err != nil {
				logging.Ctx(ctx).Errorf("[refetch-metadata] SetDocumentCitationCount(%s): %v", docID, err)
			} else {
				refreshed = true
			}
		}
	}

	// ── Citing papers (both sources, merged) ─────────────────────────────────
	// Same merge as references, in the other direction. The cache is replaced
	// only on a non-empty result, so citers gathered earlier from a source that
	// is momentarily down survive.
	if useOC {
		step(keyCitingOC, stepQuerying, "Fetching citing papers…", 0)
	} else {
		step(keyCitingOC, stepSkipped, "OpenCitations disabled in settings", 0)
	}
	if useOA {
		step(keyCitingOA, stepQuerying, "Fetching citing papers…", 0)
	} else {
		step(keyCitingOA, stepSkipped, "OpenAlex disabled in settings", 0)
	}
	if useOC || useOA {
		pctx, cancel := context.WithTimeout(ctx, 90*time.Second)
		citing := FetchCitingPapersDetailed(pctx, doi, useOC, useOA)
		cancel()
		reportSource(step, keyCitingOC, citing.OpenCitations, "citing papers", "No citing papers")
		reportSource(step, keyCitingOA, citing.OpenAlex, "citing papers", "No citing papers")
		if citing.anySourceAnswered() {
			contacted = true
		}
		if len(citing.Papers) > 0 {
			if err := db.UpsertCitingPapers(docID, citing.Papers); err != nil {
				logging.Ctx(ctx).Errorf("[refetch-metadata] UpsertCitingPapers(%s): %v", docID, err)
			} else {
				refreshed = true
			}
		}
	}

	// Stamp the refresh time so the 24h throttle starts counting. A clean
	// "found nothing" run still counts — a source that answered "0 citations" or
	// "no references indexed" did its job — but a run where every enabled source
	// errored does not, so the user can retry without waiting out the window.
	if contacted {
		if err := db.MarkCitationsRefreshed(docID); err != nil {
			logging.Ctx(ctx).Errorf("[refetch-metadata] MarkCitationsRefreshed(%s): %v", docID, err)
		}
	}
	return refreshed
}

// citationCountDetail renders a human label for an authoritative citation count,
// treating 0 as a valid answer ("0 citations") rather than a failure.
func citationCountDetail(count int) string {
	if count == 1 {
		return "1 citation"
	}
	return fmt.Sprintf("%d citations", count)
}

// reportSource emits the step row for one source of a list-shaped group
// (references, citing papers), turning its SourceResult into the status the
// modal renders. A source that answered with nothing is "empty", not an error —
// the distinction is what tells the user whether the paper is missing from that
// index or the index was unreachable.
func reportSource(step func(key, status, detail string, count int), key string, r rag.SourceResult, noun, emptyDetail string) {
	switch {
	case !r.Queried:
		return // already reported as skipped
	case r.Err != nil:
		step(key, stepError, "Request failed", r.Count)
	case r.Count > 0:
		step(key, stepOK, fmt.Sprintf("Found %d %s", r.Count, noun), r.Count)
	default:
		step(key, stepEmpty, emptyDetail, 0)
	}
}

// reportCount emits the step row for one source of the cited-by count, where 0
// is a real answer ("indexed, no citations yet") rather than an empty result.
func reportCount(step func(key, status, detail string, count int), key string, r rag.SourceResult) {
	switch {
	case !r.Queried:
		return // already reported as skipped
	case r.Err != nil:
		step(key, stepError, "Request failed", 0)
	default:
		step(key, stepOK, citationCountDetail(r.Count), r.Count)
	}
}

// humanizeDuration renders a positive duration as a short "Nh Nm" string for the
// throttle message (e.g. "23h 12m", "45m"). Sub-minute remainders show "1m".
func humanizeDuration(d time.Duration) string {
	if d < time.Minute {
		return "1m"
	}
	h := int(d / time.Hour)
	m := int((d % time.Hour) / time.Minute)
	switch {
	case h > 0 && m > 0:
		return fmt.Sprintf("%dh %dm", h, m)
	case h > 0:
		return fmt.Sprintf("%dh", h)
	default:
		return fmt.Sprintf("%dm", m)
	}
}
