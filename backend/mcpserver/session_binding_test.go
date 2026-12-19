package mcpserver

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/Jumpst3r/amberglow/backend/middleware"
)

// testAuth stands in for jwtAuthMiddleware: it takes the account from a test
// header and puts its claims where jwtAuthMiddleware puts them.
func testAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		claims := &middleware.UserClaims{Email: r.Header.Get("X-Test-User"), Role: "user"}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), userClaimsCtxKey, claims)))
	})
}

func postMCP(t *testing.T, url, user, sessionID, body string) *http.Response {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, url, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("Authorization", "Bearer test")
	req.Header.Set("X-Test-User", user)
	if sessionID != "" {
		req.Header.Set("Mcp-Session-Id", sessionID)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = resp.Body.Close() })
	return resp
}

// An MCP session runs every call on the context of the request that opened
// it, so the session must be refused to any other account: otherwise a token
// revoked after it opened a session keeps working through that session with
// any other account's valid token.
func TestMCPSessionIsBoundToTheAccountThatOpenedIt(t *testing.T) {
	server := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "1"}, nil)
	h := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server }, nil)
	srv := httptest.NewServer(testAuth(bindSessionUser(h)))
	defer srv.Close()

	init := postMCP(t, srv.URL, "alice", "", `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"t","version":"1"}}}`)
	if init.StatusCode != http.StatusOK {
		t.Fatalf("initialize: %d", init.StatusCode)
	}
	sessionID := init.Header.Get("Mcp-Session-Id")
	if sessionID == "" {
		t.Fatal("initialize returned no session id")
	}

	ping := `{"jsonrpc":"2.0","id":2,"method":"ping"}`
	if resp := postMCP(t, srv.URL, "mallory", sessionID, ping); resp.StatusCode != http.StatusForbidden {
		t.Errorf("another account on alice's session: %d, want 403", resp.StatusCode)
	}
	if resp := postMCP(t, srv.URL, "alice", sessionID, ping); resp.StatusCode == http.StatusForbidden {
		t.Errorf("alice on her own session: %d", resp.StatusCode)
	}
}

// The SDK hands receiving middleware the raw params of tools/call; the rate
// limiter must recognise them, or every call goes through unmetered.
func TestToolCallNameReadsWhatTheSDKSends(t *testing.T) {
	ctx := context.Background()
	server := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "1"}, nil)
	type noArgs struct{}
	mcp.AddTool(server, &mcp.Tool{Name: "echo"}, func(context.Context, *mcp.CallToolRequest, noArgs) (*mcp.CallToolResult, any, error) {
		return &mcp.CallToolResult{}, nil, nil
	})
	var seen string
	var recognised bool
	server.AddReceivingMiddleware(func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
			if method == "tools/call" {
				seen, recognised = toolCallName(req)
			}
			return next(ctx, method, req)
		}
	})
	ct, st := mcp.NewInMemoryTransports()
	ss, err := server.Connect(ctx, st, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer ss.Close()
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "client", Version: "1"}, nil).Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()
	if _, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "echo"}); err != nil {
		t.Fatal(err)
	}
	if !recognised || seen != "echo" {
		t.Fatalf("toolCallName = %q, %v; want \"echo\", true", seen, recognised)
	}
}
