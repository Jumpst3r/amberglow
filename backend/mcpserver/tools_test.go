package mcpserver

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// toolSchema is the part of a tool's advertised input schema these tests read.
// The client sees it as raw JSON — which is the point: this is the schema as
// it goes over the wire to an agent, not the Go struct it was inferred from.
type toolSchema struct {
	Properties map[string]json.RawMessage `json:"properties"`
	Required   []string                   `json:"required"`
}

func schemaOf(t *testing.T, tool *mcp.Tool) toolSchema {
	t.Helper()
	raw, err := json.Marshal(tool.InputSchema)
	if err != nil {
		t.Fatalf("marshalling the input schema of %s: %v", tool.Name, err)
	}
	var schema toolSchema
	if err := json.Unmarshal(raw, &schema); err != nil {
		t.Fatalf("reading the input schema of %s: %v", tool.Name, err)
	}
	return schema
}

// The tool surface is a contract with agents that are not in this repository:
// a tool that fails to register, or an argument struct whose schema cannot be
// inferred, is invisible here and only shows up as a missing capability in
// someone else's terminal. This connects a real client to a real server over
// an in-memory transport and reads back what the server advertises. It needs
// no database — listing tools never calls a handler.

func listToolSchemas(t *testing.T) map[string]*mcp.Tool {
	t.Helper()
	ctx := context.Background()

	server := mcp.NewServer(&mcp.Implementation{Name: "techno-rag", Version: "test"}, nil)
	registerTools(server)

	clientTransport, serverTransport := mcp.NewInMemoryTransports()
	serverSession, err := server.Connect(ctx, serverTransport, nil)
	if err != nil {
		t.Fatalf("connecting the server: %v", err)
	}
	t.Cleanup(func() { serverSession.Close() })

	client := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "test"}, nil)
	session, err := client.Connect(ctx, clientTransport, nil)
	if err != nil {
		t.Fatalf("connecting the client: %v", err)
	}
	t.Cleanup(func() { session.Close() })

	res, err := session.ListTools(ctx, nil)
	if err != nil {
		t.Fatalf("listing tools: %v", err)
	}
	tools := make(map[string]*mcp.Tool, len(res.Tools))
	for _, tool := range res.Tools {
		tools[tool.Name] = tool
	}
	return tools
}

func TestEveryToolIsAdvertised(t *testing.T) {
	tools := listToolSchemas(t)

	for _, name := range []string{
		// Reading the library.
		"list_collections", "list_documents", "query_rag", "search_library",
		"find_related_work", "present_answer",
		// Organizing it.
		"set_tags", "add_to_collection", "create_collection", "rename_collection",
		"move_collection", "delete_collection", "update_document_metadata",
		"trash_documents", "restore_documents", "list_trash",
		// Ingesting, tags, single documents and duplicates.
		"upload_document", "get_job_status", "list_tags", "rename_tag", "delete_tag",
		"get_document", "export_citations", "find_duplicates", "merge_documents",
	} {
		tool, ok := tools[name]
		if !ok {
			t.Errorf("the server does not advertise %s", name)
			continue
		}
		if tool.Description == "" {
			t.Errorf("%s has no description; an agent has nothing to choose it by", name)
		}
		if tool.InputSchema == nil {
			t.Errorf("%s has no input schema", name)
		}
	}
}

func TestOrganizeToolsAskForWhatTheyNeed(t *testing.T) {
	tools := listToolSchemas(t)

	// A required argument the agent can omit is a tool that silently does the
	// wrong thing — move_collection in particular, where an absent
	// destination would read as "move it to the top level".
	for name, want := range map[string][]string{
		"create_collection":        {"path"},
		"rename_collection":        {"collection", "new_name"},
		"move_collection":          {"collection", "new_parent"},
		"delete_collection":        {"collection"},
		"update_document_metadata": {"document_id"},
		"trash_documents":          {"document_ids"},
		"restore_documents":        {"document_ids"},
		"upload_document":          {"content_base64", "file_name"},
		"rename_tag":               {"tag", "new_name"},
		"delete_tag":               {"tag"},
		"get_document":             {"document_id"},
		"merge_documents":          {"keep_id", "duplicate_ids"},
		"set_tags":                 {"document_id"},
	} {
		tool, ok := tools[name]
		if !ok {
			t.Errorf("%s is not advertised", name)
			continue
		}
		schema := schemaOf(t, tool)
		required := map[string]bool{}
		for _, field := range schema.Required {
			required[field] = true
		}
		for _, field := range want {
			if !required[field] {
				t.Errorf("%s does not require %q (required: %v)", name, field, schema.Required)
			}
		}
	}

	// Every correctable metadata field is optional, so an agent fixing a year
	// does not have to resend a title it never read.
	meta := tools["update_document_metadata"]
	if meta == nil {
		t.Fatal("update_document_metadata is not advertised")
	}
	schema := schemaOf(t, meta)
	for _, field := range []string{"title", "authors", "venue", "year", "doi", "publisher", "volume", "number", "pages", "abstract", "version"} {
		if _, ok := schema.Properties[field]; !ok {
			t.Errorf("update_document_metadata cannot set %q", field)
		}
		for _, req := range schema.Required {
			if req == field {
				t.Errorf("update_document_metadata requires %q; it should be optional", field)
			}
		}
	}
}
