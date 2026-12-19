package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/logging"
	"github.com/Jumpst3r/amberglow/backend/middleware"
)

// MCP is the surface most likely to be driven unattended: an agent calls tools
// in a loop, and nothing in the protocol asks it to slow down. So the budgets
// the REST API applies to ingestion and model calls apply here too.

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
// in this process at once. Per process, like the REST concurrency caps: it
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

		toolName, ok := toolCallName(req)
		if !ok {
			// Fail closed: an unmetered call is what this middleware exists
			// to prevent. The server receives *mcp.CallToolParamsRaw; a type
			// that this does not know means the SDK changed.
			return nil, errors.New("unrecognised tool call")
		}

		user := userFromContext(ctx)
		if user == nil {
			// Unauthenticated calls never reach here — the JWT middleware
			// rejects them — so this is a bug, not a caller's problem. Refuse
			// rather than charge an unknown account.
			return nil, errors.New("unauthenticated tool call")
		}

		if err := checkListArguments(req); err != nil {
			return nil, err
		}

		limit := middleware.MCPToolLimit()
		cost := float64(1)
		if expensiveTools[toolName] {
			cost = middleware.MCPExpensiveToolCost
		}

		key := limit.Name + "|user:" + user.Email
		budgetCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
		allowed, err := db.ConsumeRateLimit(budgetCtx, key, float64(limit.Burst), float64(limit.RPS), cost)
		cancel()
		if err != nil {
			// An unreachable budget store is not a reason to let an agent loop
			// run unmetered, and unlike a browser there is nobody watching.
			logging.Ctx(ctx).Errorf("mcp rate limit for %s: %v", toolName, err)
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

// maxListArgument is the most items a list argument of one tool call may
// hold. A call is charged as one unit however many documents it names, so a
// call naming a whole library would do a library's work for one; an agent
// with more to do splits it across calls, each charged.
const maxListArgument = 500

// checkListArguments refuses a tools/call whose arguments hold a list (at the
// top level, as every tool takes them) of more than maxListArgument items.
func checkListArguments(req mcp.Request) error {
	var raw json.RawMessage
	switch p := req.GetParams().(type) {
	case *mcp.CallToolParamsRaw:
		if p != nil {
			raw = p.Arguments
		}
	case *mcp.CallToolParams:
		if p != nil && p.Arguments != nil {
			b, err := json.Marshal(p.Arguments)
			if err != nil {
				return errors.New("unreadable tool arguments")
			}
			raw = b
		}
	}
	if len(raw) == 0 {
		return nil
	}
	var args map[string]json.RawMessage
	if json.Unmarshal(raw, &args) != nil {
		// Not an object: the tool's own decoding refuses it.
		return nil
	}
	for name, v := range args {
		var list []json.RawMessage
		if json.Unmarshal(v, &list) == nil && len(list) > maxListArgument {
			return fmt.Errorf("%s lists %d items; at most %d go in one call, so split it across several", name, len(list), maxListArgument)
		}
	}
	return nil
}

// toolCallName is the tool that a tools/call request names. A server
// receives the raw form (*mcp.CallToolParamsRaw, the params of
// *mcp.CallToolRequest); the typed form is accepted too.
func toolCallName(req mcp.Request) (string, bool) {
	switch p := req.GetParams().(type) {
	case *mcp.CallToolParamsRaw:
		if p != nil {
			return p.Name, true
		}
	case *mcp.CallToolParams:
		if p != nil {
			return p.Name, true
		}
	}
	return "", false
}

// acquireToolSlot reserves one of the caller's concurrent tool-call slots in
// this process, returning a release function and whether a slot was free.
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
