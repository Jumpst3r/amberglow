package mcpserver

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"encoding/json"

	"github.com/Jumpst3r/amberglow/backend/aiusage"
	"github.com/Jumpst3r/amberglow/backend/conversation"
	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/logging"
	"github.com/Jumpst3r/amberglow/backend/logsafe"
	"github.com/Jumpst3r/amberglow/backend/tracing"
)

func registerTools(server *mcp.Server) {
	registerListCollections(server)
	registerListDocuments(server)
	registerQueryRAG(server)
	registerPresentAnswer(server)
	registerFindRelatedWork(server)
	registerUploadDocument(server)
	registerGetJobStatus(server)
	registerLibraryTools(server)
	registerOrganizeTools(server)
	registerDocumentTools(server)
}

// ── list_collections ────────────────────────────────────────────────────

type listCollectionsArgs struct{}

func registerListCollections(server *mcp.Server) {
	mcp.AddTool(server, &mcp.Tool{
		Name: "list_collections",
		Description: "List collections you own and collections shared with you. Collections organize documents into groups, and they nest: a collection inside another is named by its path, \"Thesis/Related Work\". " +
			"Use collection paths with the 'collections' filter in query_rag and with upload_document; use collection_id to scope query_rag or list_documents to a single collection — required for collections shared with you. " +
			"Naming a collection always includes everything nested under it, and sharing one shares its whole subtree.",
	}, func(ctx context.Context, req *mcp.CallToolRequest, _ listCollectionsArgs) (*mcp.CallToolResult, any, error) {
		user := userFromContext(ctx)
		if user == nil {
			return errResult("authentication required"), nil, nil
		}

		owned, err := db.ListCollectionsByOwnerID(user.Email)
		if err != nil {
			return errResult("failed to list collections: " + err.Error()), nil, nil
		}
		shared, err := db.ListSharedCollectionsForUser(user.Email)
		if err != nil {
			return errResult("failed to list shared collections: " + err.Error()), nil, nil
		}
		// Collection names that predate the collections table only exist as
		// the documents.collection text column.
		legacyNames, err := db.ListCollectionsByUserID(user.Email)
		if err != nil {
			return errResult("failed to list collections: " + err.Error()), nil, nil
		}

		if len(owned) == 0 && len(shared) == 0 && len(legacyNames) == 0 {
			return textResult("No collections found. Documents not assigned to a collection are still searchable. Use the 'collection' parameter in upload_document to organize new uploads."), nil, nil
		}

		// Collections are reported by path, which is how every name-addressed
		// tool argument identifies one: a bare name is only unique among a
		// collection's siblings.
		paths := db.CollectionPaths(owned)
		ownedNames := make(map[string]bool, len(owned))
		var b strings.Builder
		if len(owned) > 0 {
			b.WriteString(fmt.Sprintf("Your collections (%d):\n\n", len(owned)))
			for i, c := range owned {
				ownedNames[paths[c.ID]] = true
				// Counted over the subtree, so a parent reports what opening
				// it would show.
				count, _ := db.CountDocumentsByCollectionID(c.ID)
				b.WriteString(fmt.Sprintf("%d. %s — %d document(s)\n   collection_id: %s\n", i+1, paths[c.ID], count, c.ID))
			}
		}
		var legacyOnly []string
		for _, name := range legacyNames {
			if !ownedNames[name] {
				legacyOnly = append(legacyOnly, name)
			}
		}
		if len(legacyOnly) > 0 {
			b.WriteString(fmt.Sprintf("\nOther collection names in your library (%d, filter by name only):\n\n", len(legacyOnly)))
			for i, name := range legacyOnly {
				b.WriteString(fmt.Sprintf("%d. %s\n", i+1, name))
			}
		}
		if len(shared) > 0 {
			sharedEntries := db.FlattenSharedCollections(shared)
			b.WriteString(fmt.Sprintf("\nShared with you (%d):\n\n", len(sharedEntries)))
			for i, entry := range sharedEntries {
				c := entry.Collection
				b.WriteString(fmt.Sprintf("%d. %s — shared by %s (%s access), %d document(s)\n   collection_id: %s\n", i+1, entry.Path, c.OwnerName, c.Permission, c.DocumentCount, c.ID))
			}
		}
		b.WriteString("\nNote: documents not assigned to any collection are always included in searches of your own library unless you filter by specific collections. To search or list a shared collection, pass its collection_id. A collection's document count, listing and search scope all include the collections nested inside it.")
		return textResult(b.String()), nil, nil
	})
}

// ── list_documents ──────────────────────────────────────────────────────

type listDocumentsArgs struct {
	Collection   string `json:"collection,omitempty" jsonschema:"optional collection path to filter by, e.g. 'Thesis' or 'Thesis/Related Work' — includes everything nested under it; omit to list all documents"`
	CollectionID string `json:"collection_id,omitempty" jsonschema:"optional collection ID to list — required for collections shared with you (see list_collections)"`
	Tag          string `json:"tag,omitempty" jsonschema:"optional tag name: list only documents carrying it (case-insensitive)"`
	Limit        int    `json:"limit,omitempty" jsonschema:"maximum documents to return (default 50, max 200)"`
	Offset       int    `json:"offset,omitempty" jsonschema:"skip this many documents first, for paging through a large library (default 0)"`
	Compact      bool   `json:"compact,omitempty" jsonschema:"set true for one line per document (title, year, tags, id) — use it to scan a whole library cheaply"`
}

const (
	defaultListLimit = 50
	maxListLimit     = 200
)

func registerListDocuments(server *mcp.Server) {
	mcp.AddTool(server, &mcp.Tool{
		Name: "list_documents",
		Description: "List documents in your library with metadata (title, authors, venue, year, DOI, citation count, page count, collection and tags), newest first. " +
			"Filter by collection path (which includes its sub-collections), by collection_id (required for collections shared with you), or by tag. " +
			"Results are paged: 50 by default, up to 200 with limit, and offset continues from where the last page ended. Pass compact=true for one line per document.",
	}, func(ctx context.Context, req *mcp.CallToolRequest, args listDocumentsArgs) (*mcp.CallToolResult, any, error) {
		user := userFromContext(ctx)
		if user == nil {
			return errResult("authentication required"), nil, nil
		}

		var docs []db.Document
		var err error
		if args.CollectionID != "" {
			ok, aerr := db.UserHasCollectionAccess(user.Email, args.CollectionID, "read")
			if aerr != nil || !ok {
				return errResult("collection not found or access denied"), nil, nil
			}
			docs, err = db.ListDocumentsByCollectionIDForUser(args.CollectionID, user.Email)
		} else {
			docs, err = db.ListDocumentsByUserID(user.Email)
		}
		if err != nil {
			return errResult("failed to list documents: " + err.Error()), nil, nil
		}

		scope := "your library"
		if path := strings.Trim(strings.TrimSpace(args.Collection), "/"); path != "" && args.CollectionID == "" {
			docs = filterByCollectionPath(docs, path)
			scope = fmt.Sprintf("collection %q (including its sub-collections)", path)
		}

		tags, err := db.ListTagsForDocuments(user.Email, documentIDs(docs))
		if err != nil {
			logging.Ctx(ctx).Errorf("mcp list_documents: tags: %v", err)
			return errResult("failed to load tags"), nil, nil
		}
		for i := range docs {
			docs[i].Tags = tags[docs[i].ID]
		}
		if tag := strings.TrimSpace(args.Tag); tag != "" {
			docs = filterByTag(docs, tag)
			scope += fmt.Sprintf(", tagged %q", tag)
		}

		return textResult(formatDocumentPage(docs, scope, args.Offset, args.Limit, args.Compact)), nil, nil
	})
}

// filterByCollectionPath keeps the documents filed in path or anywhere below
// it — the same subtree a collection's count and its collection_id listing
// cover, so the two ways of naming a collection agree.
func filterByCollectionPath(docs []db.Document, path string) []db.Document {
	in := func(p string) bool {
		return p == path || strings.HasPrefix(p, path+db.CollectionPathSeparator)
	}
	var out []db.Document
	for _, d := range docs {
		match := in(d.Collection)
		for _, p := range d.Collections {
			if match {
				break
			}
			match = in(p)
		}
		if match {
			out = append(out, d)
		}
	}
	return out
}

func filterByTag(docs []db.Document, tag string) []db.Document {
	var out []db.Document
	for _, d := range docs {
		for _, t := range d.Tags {
			if strings.EqualFold(t.Name, tag) {
				out = append(out, d)
				break
			}
		}
	}
	return out
}

func documentIDs(docs []db.Document) []string {
	ids := make([]string, len(docs))
	for i, d := range docs {
		ids[i] = d.ID
	}
	return ids
}

// ── query_rag ───────────────────────────────────────────────────────────

type queryRAGArgs struct {
	Query        string   `json:"query" jsonschema:"the search query to run against indexed documents"`
	Collections  []string `json:"collections,omitempty" jsonschema:"optional list of collection names to search within your own library — omit to search all your documents"`
	CollectionID string   `json:"collection_id,omitempty" jsonschema:"optional collection ID to scope the search to a single collection — required for collections shared with you (see list_collections)"`
	DocID        string   `json:"doc_id,omitempty" jsonschema:"optional document ID to scope the search to a single document (see list_documents)"`
}

func registerQueryRAG(server *mcp.Server) {
	mcp.AddTool(server, &mcp.Tool{
		Name:        "query_rag",
		Description: "Search your indexed documents. Returns the top relevant chunks with source metadata (file name, page, section heading, relevance score). Does NOT generate an AI answer — returns raw source chunks for you to synthesize. Scope the search with collections (names, own library), collection_id (single collection, including ones shared with you), or doc_id (single document) — use list_collections and list_documents to discover IDs.",
	}, func(ctx context.Context, req *mcp.CallToolRequest, args queryRAGArgs) (*mcp.CallToolResult, any, error) {
		user := userFromContext(ctx)
		if user == nil {
			return errResult("authentication required"), nil, nil
		}

		if strings.TrimSpace(args.Query) == "" {
			return errResult("query is required"), nil, nil
		}
		// A doc_id that names nothing searchable would otherwise come back as
		// "no relevant chunks", which reads as "the paper does not discuss
		// this" when the truth is "that paper is not there".
		if args.DocID != "" {
			if _, _, err := readableDocument(user.Email, args.DocID); err != nil {
				return errResult(err.Error()), nil, nil
			}
		}

		// Shared documents and collections are indexed under their owner's
		// user ID — resolve the effective search scope exactly like the web
		// conversation endpoint does (includes the access check).
		searchUserID, scope, err := conversation.ResolveSearchScope(user.Email, args.DocID, args.CollectionID)
		if err != nil {
			return errResult(err.Error()), nil, nil
		}

		usageCtx := aiusage.WithAttribution(ctx, user.Email, "mcp_retrieval", args.DocID)
		// Same two-party rule as the web conversation endpoint: the agent's
		// operator and the owner of the library being searched.
		usageCtx = tracing.WithContentConsent(usageCtx, db.TraceContentConsent(user.Email, searchUserID), user.Email, searchUserID)
		var sources []conversation.Source
		if args.DocID != "" {
			sources, err = conversation.RunPipelineSingleDocChunksOnly(usageCtx, args.Query, searchUserID, args.DocID)
		} else {
			// collection_id already resolved the scope (including its
			// descendants); otherwise the agent named collections in its own
			// library, which resolve here the same way the web client's do.
			if scope.Empty() && len(args.Collections) > 0 {
				scope = conversation.ResolveOwnCollectionScope(user.Email, args.Collections)
			}
			sources, err = conversation.RunPipelineChunksOnly(usageCtx, args.Query, searchUserID, scope)
		}
		if err != nil {
			return errResult(queryFailure(ctx, err)), nil, nil
		}

		if len(sources) == 0 {
			return textResult("No relevant chunks found for your query. Try different wording, a broader scope, or search_library to check the paper you have in mind is in the library."), nil, nil
		}
		result := formatSources(sources)
		result += "\nAfter synthesizing your answer from these chunks, call the present_answer tool to give the user a formatted answer page with proper source citations."
		return textResult(result), nil, nil
	})
}

// ── present_answer ──────────────────────────────────────────────────────

// mcpSource mirrors conversation.Source for proper JSON schema generation.
// json.RawMessage produces an integer-array schema (since it's []byte),
// which causes MCP agents to send garbage for sources.
type mcpSource struct {
	DocID          string  `json:"doc_id" jsonschema:"document ID"`
	FileName       string  `json:"file_name" jsonschema:"source file name"`
	Page           int     `json:"page" jsonschema:"page number"`
	SectionHeading string  `json:"section_heading,omitempty" jsonschema:"section heading in the document"`
	Text           string  `json:"text" jsonschema:"chunk text content"`
	Score          float64 `json:"score" jsonschema:"relevance score"`
	Authors        string  `json:"authors,omitempty" jsonschema:"document authors"`
	Description    string  `json:"description,omitempty" jsonschema:"document description"`
	Version        string  `json:"version,omitempty" jsonschema:"document version"`
}

// mcpAnswerPart mirrors conversation.AnswerPart for MCP schema generation.
type mcpAnswerPart struct {
	Markdown   string               `json:"markdown" jsonschema:"Markdown text with {cite:N} markers where N is 0-based index into this part's references array"`
	References []mcpAnswerReference `json:"references" jsonschema:"citation data for this part"`
}

// mcpAnswerReference mirrors conversation.AnswerReference for MCP schema generation.
type mcpAnswerReference struct {
	SourceIndex int    `json:"source_index" jsonschema:"1-based source number matching [Source N] from query_rag"`
	Quote       string `json:"quote" jsonschema:"verbatim extract from the source"`
}

type presentAnswerArgs struct {
	Query    string          `json:"query" jsonschema:"the original question or query being answered"`
	TLDR     string          `json:"tldr" jsonschema:"concise 1-2 sentence summary of the answer"`
	Markdown string          `json:"markdown,omitempty" jsonschema:"full answer in Markdown with inline citations using [^N|verbatim quote] syntax where N is the 1-based source index from query_rag results — the preferred format"`
	Parts    []mcpAnswerPart `json:"parts,omitempty" jsonschema:"alternative to markdown: answer parts whose markdown carries {cite:N} markers indexing that part's own references array (0-based); use only when you cannot use markdown"`
	Sources  []mcpSource     `json:"sources" jsonschema:"array of source chunks returned by query_rag — pass them through unchanged"`
}

func registerPresentAnswer(server *mcp.Server) {
	mcp.AddTool(server, &mcp.Tool{
		Name: "present_answer",
		Description: `Present your synthesized answer to the user as a formatted, citable page with proper source attribution. IMPORTANT: You should ALWAYS call this tool after answering a question using one (or multiple, query_rag can be called several time to get more details) query_rag results.

Provide your answer as Markdown in the "markdown" field.

## Citation rules (CRITICAL — follow these exactly)
Use inline citations with this syntax: [^N|verbatim quote] where N is the 1-based source number matching [Source N] from query_rag results.

- The verbatim quote MUST be copied character-for-character from the source text. Do NOT paraphrase, abbreviate, or use ellipses ("...") inside the quote. If the passage is too long, pick a shorter contiguous substring — never abridge with ellipses.
- N MUST correspond to the correct [Source N] that actually contains the quoted text. Double-check: does [Source N] really contain this exact string? If not, find the right source number.
- Keep quotes short: 1–2 sentences max. Pick the most relevant contiguous fragment.
- Place the citation immediately after the sentence or clause it supports.
- Only cite when making a specific factual claim grounded in a retrieved source. How densely to cite is your call: connective prose and your own synthesis need no marker.
- You may place multiple citations in one sentence, e.g. [^1|quote A] [^3|quote B].
- The verbatim quote inside [^N|…] must NOT contain a pipe character "|" or closing bracket "]".

## Writing rules
- Write in your own words — paraphrase and synthesize. The ONLY place to copy source text verbatim is inside citation [^N|…] markers.
- Pick the structure the content calls for. Prose paragraphs are the default for an argument; use a list for genuinely enumerable items (register fields, step-by-step procedures, flag values), a table for a comparison across several dimensions, and headings when the answer spans distinct topics. There is no target length or paragraph count — let the question and the sources decide.
- Do NOT add a concluding summary or recap paragraph — the tldr field serves that purpose.
- Do NOT quote or name section titles from the sources (e.g. "As described in section 4.2…"). Just state the facts; citations already link to the source.

## Sources field
Pass the sources array from query_rag results through UNCHANGED. Do not reorder, filter, or modify them — the citation indices must match.

## Verification
Before anything is saved, every source is checked against the library (its doc_id must be a document you can read, and its text must come from that document) and every quote is checked against the source it cites. The answer needs at least one source and at least one citation. If anything fails, nothing is saved and the call returns the list of problems: fix them and call again. The page shows each source's file name, title, authors and page as the library records them, and renders Markdown only: HTML tags are removed.

It creates a shareable page and returns a URL — show this URL to the user so they can view your answer with full formatting and source citations.`,
	}, func(ctx context.Context, req *mcp.CallToolRequest, args presentAnswerArgs) (*mcp.CallToolResult, any, error) {
		user := userFromContext(ctx)
		if user == nil {
			return errResult("authentication required"), nil, nil
		}

		if args.Query == "" {
			return errResult("query is required"), nil, nil
		}
		if len(args.Parts) == 0 && strings.TrimSpace(args.Markdown) == "" {
			return errResult("either 'markdown' or 'parts' is required"), nil, nil
		}

		// The page renders markdown; HTML in it is dropped before anything
		// is checked, so what is verified is what the page shows.
		args.Markdown = stripRawHTML(args.Markdown)
		for i := range args.Parts {
			args.Parts[i].Markdown = stripRawHTML(args.Parts[i].Markdown)
		}

		// Nothing is saved until every source is real and every citation
		// holds: the page is what the user reads as verified, so a broken
		// citation is sent back to the agent to fix rather than published.
		// Each source's display metadata is replaced with the library's.
		problems, err := validateAnswer(ctx, user.Email, args.Sources, args.Markdown, args.Parts)
		if err != nil {
			logging.Ctx(ctx).Errorf("[mcp present_answer] validating sources: %v", err)
			return errResult("could not verify the sources right now; try again shortly"), nil, nil
		}
		if len(problems) > 0 {
			return errResult(fmt.Sprintf(
				"The answer was not saved: %d citation problem(s) need fixing first.\n- %s\nFix these and call present_answer again with the same sources.",
				len(problems), strings.Join(problems, "\n- "),
			)), nil, nil
		}

		var saJSON []byte

		if len(args.Parts) > 0 {
			// Structured parts, each with its own references.
			parts := make([]conversation.AnswerPart, len(args.Parts))
			for i, p := range args.Parts {
				refs := make([]conversation.AnswerReference, len(p.References))
				for j, r := range p.References {
					refs[j] = conversation.AnswerReference{SourceIndex: r.SourceIndex, Quote: r.Quote}
				}
				parts[i] = conversation.AnswerPart{Markdown: p.Markdown, References: refs}
			}
			ca := conversation.CitedAnswer{TLDR: args.TLDR, Parts: parts}
			var err error
			saJSON, err = json.Marshal(ca)
			if err != nil {
				return errResult("failed to marshal answer: " + err.Error()), nil, nil
			}
		} else if args.Markdown != "" {
			// Markdown format with inline [^N|quote] citations.
			ma := conversation.MarkdownAnswer{TLDR: args.TLDR, Markdown: args.Markdown}
			var err error
			saJSON, err = json.Marshal(ma)
			if err != nil {
				return errResult("failed to marshal answer: " + err.Error()), nil, nil
			}
		} else {
			return errResult("either 'parts' or 'markdown' is required"), nil, nil
		}

		var srcJSON json.RawMessage
		if len(args.Sources) > 0 {
			var err error
			srcJSON, err = json.Marshal(args.Sources)
			if err != nil {
				return errResult("failed to marshal sources: " + err.Error()), nil, nil
			}
		} else {
			srcJSON = json.RawMessage("[]")
		}

		id := uuid.New().String()
		conv := &db.Conversation{
			ID:               id,
			UserEmail:        user.Email,
			Query:            args.Query,
			StructuredAnswer: string(saJSON),
			Sources:          srcJSON,
		}

		// A saved answer is stored data: refused, saying why, when the
		// account is over its storage limit. A usage read that fails lets
		// it through; one answer page is small.
		size := int64(len(conv.Query) + len(conv.StructuredAnswer) + len(conv.Sources))
		if err := db.CheckDataGrowth(user.Email, size); err != nil {
			var limitErr *db.StorageLimitError
			if errors.As(err, &limitErr) {
				return errResult(limitErr.Error() + ". Empty the trash or remove papers, notes or conversations to free space, then try again."), nil, nil
			}
			logging.Ctx(ctx).Warnf("[mcp present_answer] storage check: %v", err)
		}

		if err := db.InsertConversation(conv); err != nil {
			return errResult("failed to save conversation: " + err.Error()), nil, nil
		}

		// FRONTEND_URL may be "/" or empty when the backend doesn't know its
		// public origin; fall back to a path the user can open on their
		// instance.
		baseURL := strings.TrimRight(os.Getenv("FRONTEND_URL"), "/")
		url := "/conversation/" + id
		if strings.HasPrefix(baseURL, "http://") || strings.HasPrefix(baseURL, "https://") {
			url = baseURL + url
		}

		logging.Ctx(ctx).Infof("[mcp present_answer] created conversation %s for user %s", id, logsafe.User(user.Email))

		return textResult(fmt.Sprintf("Answer page created successfully.\nURL: %s\nShare this URL with the user so they can view the formatted answer with source citations.", url)), nil, nil
	})
}

// ── helpers ─────────────────────────────────────────────────────────────

func textResult(text string) *mcp.CallToolResult {
	return &mcp.CallToolResult{
		Content: []mcp.Content{&mcp.TextContent{Text: text}},
	}
}

// queryFailure is what an agent is told when retrieval fails. The error
// itself goes to the log: an embedding or rerank refusal carries the model
// provider's response body, which is the operator's business, not the agent's.
func queryFailure(ctx context.Context, err error) string {
	switch {
	case errors.Is(err, aiusage.ErrAICreditsExhausted):
		return "query failed: " + db.AICreditsRefusalMessage(err)
	case errors.Is(err, aiusage.ErrAICreditsUnavailable):
		return "query failed: " + db.AICreditsUnavailableMessage
	}
	logging.Ctx(ctx).Errorf("mcp query_rag: %v", err)
	return "query failed: the search could not be run just now; try again shortly"
}

func errResult(msg string) *mcp.CallToolResult {
	return &mcp.CallToolResult{
		Content: []mcp.Content{&mcp.TextContent{Text: msg}},
		IsError: true,
	}
}

// formatDocumentPage renders one page of a document listing, saying how many
// there are in all and how to ask for the next page, so an agent never has to
// guess whether it has seen the whole library.
func formatDocumentPage(docs []db.Document, scope string, offset, limit int, compact bool) string {
	if len(docs) == 0 {
		return fmt.Sprintf("No documents found in %s.", scope)
	}
	if limit <= 0 {
		limit = defaultListLimit
	}
	if limit > maxListLimit {
		limit = maxListLimit
	}
	if offset < 0 {
		offset = 0
	}
	total := len(docs)
	if offset >= total {
		return fmt.Sprintf("%s holds %d document(s); offset %d is past the end.", scope, total, offset)
	}
	end := offset + limit
	if end > total {
		end = total
	}
	page := docs[offset:end]

	var b strings.Builder
	fmt.Fprintf(&b, "%d document(s) in %s; showing %d–%d.\n\n", total, scope, offset+1, end)
	for i, d := range page {
		n := offset + i + 1
		if compact {
			fmt.Fprintf(&b, "%d. %s", n, documentTitle(&d))
			if d.PubYear != "" {
				fmt.Fprintf(&b, " (%s)", d.PubYear)
			}
			if len(d.Tags) > 0 {
				fmt.Fprintf(&b, " [tags: %s]", strings.Join(tagNames(d.Tags), ", "))
			}
			fmt.Fprintf(&b, " — %s\n", d.ID)
			continue
		}
		writeDocument(&b, n, d)
	}
	if end < total {
		fmt.Fprintf(&b, "\n%d more: call again with offset=%d.\n", total-end, end)
	}
	return b.String()
}

func writeDocument(b *strings.Builder, n int, d db.Document) {
	fmt.Fprintf(b, "%d. %s\n", n, d.FileName)
	if d.Description != "" {
		fmt.Fprintf(b, "   Description: %s\n", d.Description)
	}
	if d.Authors != "" {
		fmt.Fprintf(b, "   Authors: %s\n", d.Authors)
	}
	if pub := publishedLine(d.Venue, d.PubYear); pub != "" {
		fmt.Fprintf(b, "   Published: %s\n", pub)
	}
	if d.DOI != "" {
		fmt.Fprintf(b, "   DOI: %s\n", d.DOI)
	}
	if d.CitationCount != nil {
		fmt.Fprintf(b, "   Citations: %d\n", *d.CitationCount)
	}
	if d.Version != "" {
		fmt.Fprintf(b, "   Version: %s\n", d.Version)
	}
	if d.Collection != "" {
		fmt.Fprintf(b, "   Collection: %s\n", d.Collection)
	}
	if len(d.Tags) > 0 {
		fmt.Fprintf(b, "   Tags: %s\n", strings.Join(tagNames(d.Tags), ", "))
	}
	if d.PossibleDuplicateOf != nil && *d.PossibleDuplicateOf != "" {
		fmt.Fprintf(b, "   Possible duplicate of: %s (matched on %s)\n", *d.PossibleDuplicateOf, d.PossibleDuplicateSignal)
	}
	pages := "unknown"
	if d.PageCount > 0 {
		pages = fmt.Sprint(d.PageCount)
	}
	fmt.Fprintf(b, "   Pages: %s | Chunks: %d | ID: %s\n\n", pages, d.ChunkCount, d.ID)
}

// publishedLine joins venue and year, leaving the year off when the venue
// already names it ("NeurIPS 2025", not "NeurIPS 2025 2025").
func publishedLine(venue, year string) string {
	venue, year = strings.TrimSpace(venue), strings.TrimSpace(year)
	if year != "" && strings.Contains(venue, year) {
		return venue
	}
	return strings.TrimSpace(venue + " " + year)
}

func tagNames(tags []db.Tag) []string {
	names := make([]string, len(tags))
	for i, t := range tags {
		names[i] = t.Name
	}
	return names
}

func formatSources(sources []conversation.Source) string {
	if len(sources) == 0 {
		return "No relevant chunks found for your query."
	}
	var b strings.Builder
	b.WriteString(fmt.Sprintf("Found %d relevant chunk(s). Use [^N|verbatim quote] to cite them, where N is the source number.\n\n", len(sources)))
	for i, s := range sources {
		b.WriteString(fmt.Sprintf("[Source %d] (score: %.4f)\n", i+1, s.Score))
		b.WriteString(fmt.Sprintf("doc_id: %s | File: %s | Page: %d", s.DocID, s.FileName, s.Page))
		if s.SectionHeading != "" {
			b.WriteString(fmt.Sprintf(" | Section: %s", s.SectionHeading))
		}
		b.WriteByte('\n')
		if s.Authors != "" {
			b.WriteString(fmt.Sprintf("Authors: %s\n", s.Authors))
		}
		if s.Description != "" {
			b.WriteString(fmt.Sprintf("Description: %s\n", s.Description))
		}
		if s.Version != "" {
			b.WriteString(fmt.Sprintf("Version: %s\n", s.Version))
		}
		b.WriteString(fmt.Sprintf("\n%s\n\n", s.Text))
	}
	return b.String()
}
