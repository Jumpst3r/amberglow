package mcpserver

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/logging"
	"github.com/Jumpst3r/amberglow/backend/middleware"
)

// MCP is the surface most likely to be driven unattended: an agent calls tools
// in a loop, and nothing in the protocol asks it to slow down. Until now none
// of these calls were limited at all, so the same budgets the REST API applies
// to ingestion and model calls are applied here (TR-011).

// expensiveTools spend the heavy cost from the shared MCP budget: each one
// either ingests a document, runs the parser, or makes a model call. Every
// other tool reads rows and spends the ordinary cost of one.
var expensiveTools = map[string]bool{
	// Runs the parser on a PDF, embeds it, then enriches it.
	"upload_document": true,
	// Retrieval plus reranking, and it is called several times per question
	// by design.
	"query_rag": true,
	// Walks the whole library's citation graph.
	"find_related_work": true,
}

// maxConcurrentToolCalls is how many tool calls one account may have running
// on this replica at once. Per replica, like the REST concurrency caps: it
// bounds this process's memory and parser slots, which is what it protects.
const maxConcurrentToolCalls = 4

var (
	inflightMu    sync.Mutex
	inflightCalls = map[string]int{}
)

// rateLimitMiddleware charges every tools/call against the caller's shared
// budget before the tool runs.
func rateLimitMiddleware(next mcp.MethodHandler) mcp.MethodHandler {
	return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
		if method != "tools/call" {
			return next(ctx, method, req)
		}

		params, ok := req.GetParams().(*mcp.CallToolParams)
		if !ok {
			return next(ctx, method, req)
		}

		user := userFromContext(ctx)
		if user == nil {
			// Unauthenticated calls never reach here — the JWT middleware
			// rejects them — so this is a bug, not a caller's problem. Refuse
			// rather than charge an unknown account.
			return nil, errors.New("unauthenticated tool call")
		}

		limit := middleware.MCPToolLimit()
		cost := float64(1)
		if expensiveTools[params.Name] {
			cost = middleware.MCPExpensiveToolCost
		}

		key := limit.Name + "|user:" + user.Email
		budgetCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
		allowed, err := db.ConsumeRateLimit(budgetCtx, key, float64(limit.Burst), float64(limit.RPS), cost)
		cancel()
		if err != nil {
			// An unreachable budget store is not a reason to let an agent loop
			// run unmetered, and unlike a browser there is nobody watching.
			logging.Ctx(ctx).Errorf("mcp rate limit for %s: %v", params.Name, err)
			return nil, errors.New("rate limiting is temporarily unavailable; retry shortly")
		}
		if !allowed {
			return nil, errors.New("rate limit exceeded for this account; slow down and retry")
		}

		release, ok := acquireToolSlot(user.Email)
		if !ok {
			return nil, errors.New("too many tool calls already running for this account")
		}
		defer release()

		return next(ctx, method, req)
	}
}

// acquireToolSlot reserves one of the caller's concurrent tool-call slots on
// this replica, returning a release function and whether a slot was free.
func acquireToolSlot(email string) (func(), bool) {
	inflightMu.Lock()
	defer inflightMu.Unlock()
	if inflightCalls[email] >= maxConcurrentToolCalls {
		return nil, false
	}
	inflightCalls[email]++
	return func() {
		inflightMu.Lock()
		defer inflightMu.Unlock()
		if inflightCalls[email] <= 1 {
			delete(inflightCalls, email)
		} else {
			inflightCalls[email]--
		}
	}, true
}
