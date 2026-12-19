package mcpserver

import (
	"context"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// A tool call naming more than maxListArgument items is refused before it is
// charged or run; one at the cap goes through.
func TestToolCallsWithOversizedListsAreRefused(t *testing.T) {
	ctx := context.Background()
	server := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "1"}, nil)
	type idsArgs struct {
		DocumentIDs []string `json:"document_ids"`
	}
	ran := 0
	mcp.AddTool(server, &mcp.Tool{Name: "file"}, func(context.Context, *mcp.CallToolRequest, idsArgs) (*mcp.CallToolResult, any, error) {
		ran++
		return &mcp.CallToolResult{}, nil, nil
	})
	server.AddReceivingMiddleware(func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
			if method == "tools/call" {
				if err := checkListArguments(req); err != nil {
					return nil, err
				}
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

	ids := make([]string, maxListArgument+1)
	for i := range ids {
		ids[i] = "d"
	}
	_, err = cs.CallTool(ctx, &mcp.CallToolParams{Name: "file", Arguments: map[string]any{"document_ids": ids}})
	if err == nil || !strings.Contains(err.Error(), "split it") || ran != 0 {
		t.Fatalf("oversized list: err = %v, ran = %d", err, ran)
	}
	if _, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "file", Arguments: map[string]any{"document_ids": ids[:maxListArgument]}}); err != nil || ran != 1 {
		t.Fatalf("list at the cap: err = %v, ran = %d", err, ran)
	}
}
