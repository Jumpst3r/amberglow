package mcpserver

import (
	"context"
	"fmt"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/library"
	"github.com/Jumpst3r/amberglow/backend/logging"
)

// registerLibraryTools adds the write and retrieval tools that let an agent
// manage a bibliography rather than only read from it: search, tag, file and
// export citations.
func registerLibraryTools(server *mcp.Server) {
	registerSearchLibrary(server)
	registerSetTags(server)
	registerAddToCollection(server)
	registerTagTools(server)
}

// ownedDocument loads a document and confirms the caller uploaded it. Agent
// tokens act as one user, and these tools all mutate or export, so collection
// membership is deliberately not enough.
func ownedDocument(userEmail, docID string) (*db.Document, error) {
	doc, err := db.GetDocument(docID)
	if err != nil {
		return nil, fmt.Errorf("document %s not found", docID)
	}
	if doc.UserID != userEmail {
		return nil, fmt.Errorf("document %s is not yours to modify", docID)
	}
	// A paper in the trash is out of the library as far as an agent is
	// concerned: it must not be tagged, moved, exported or read through these
	// tools until its owner restores it.
	if doc.DeletedAt != nil {
		return nil, fmt.Errorf("document %s is in the trash", docID)
	}
	return doc, nil
}

// ── search_library ──────────────────────────────────────────────────────

type searchLibraryArgs struct {
	Query string `json:"query" jsonschema:"search terms; supports quoted phrases, OR, and a leading minus to exclude"`
	Limit int    `json:"limit,omitempty" jsonschema:"maximum results to return (default 20, max 100)"`
}

func registerSearchLibrary(server *mcp.Server) {
	mcp.AddTool(server, &mcp.Tool{
		Name: "search_library",
		Description: "Find documents in your library by keyword across titles, authors, venues, abstracts, your notes, your highlights and your tag names. " +
			"This is a lexical search that returns matching documents — use it to locate a specific paper you half-remember. " +
			"Use query_rag instead when you want passages that answer a question.",
	}, func(ctx context.Context, req *mcp.CallToolRequest, args searchLibraryArgs) (*mcp.CallToolResult, any, error) {
		user := userFromContext(ctx)
		if user == nil {
			return errResult("authentication required"), nil, nil
		}
		query := strings.TrimSpace(args.Query)
		if query == "" {
			return errResult("query is required"), nil, nil
		}
		limit := args.Limit
		if limit <= 0 {
			limit = 20
		}
		if limit > 100 {
			limit = 100
		}

		hits, err := db.SearchLibrary(user.Email, query, limit)
		if err != nil {
			logging.Ctx(ctx).Errorf("mcp search_library: %v", err)
			return errResult("search failed"), nil, nil
		}
		if len(hits) == 0 {
			return textResult(fmt.Sprintf("No documents in your library match %q.", query)), nil, nil
		}

		hitIDs := make([]string, len(hits))
		for i, h := range hits {
			hitIDs[i] = h.ID
		}
		tags, err := db.ListTagsForDocuments(user.Email, hitIDs)
		if err != nil {
			logging.Ctx(ctx).Errorf("mcp search_library: tags: %v", err)
		}

		var b strings.Builder
		fmt.Fprintf(&b, "%d document(s) matching %q:\n\n", len(hits), query)
		for i, h := range hits {
			title := h.Description
			if title == "" {
				title = h.FileName
			}
			fmt.Fprintf(&b, "%d. %s\n", i+1, title)
			if h.Authors != "" {
				fmt.Fprintf(&b, "   authors: %s\n", h.Authors)
			}
			if meta := strings.Join(nonEmpty(h.Venue, h.PubYear, h.DOI), " · "); meta != "" {
				fmt.Fprintf(&b, "   %s\n", meta)
			}
			if h.Collection != "" {
				fmt.Fprintf(&b, "   collection: %s\n", h.Collection)
			}
			if t := tags[h.ID]; len(t) > 0 {
				fmt.Fprintf(&b, "   tags: %s\n", strings.Join(tagNames(t), ", "))
			}
			if len(h.MatchedIn) > 0 {
				fmt.Fprintf(&b, "   matched in: %s\n", strings.Join(h.MatchedIn, ", "))
			}
			if h.Snippet != "" {
				// Strip the highlight markers; an agent wants the text.
				snippet := strings.NewReplacer("[[hl]]", "", "[[/hl]]", "").Replace(h.Snippet)
				fmt.Fprintf(&b, "   …%s…\n", strings.TrimSpace(snippet))
			}
			if h.AbstractSnippet != "" {
				// Already carries its own "…" where it is cut.
				snippet := strings.NewReplacer("[[hl]]", "", "[[/hl]]", "").Replace(h.AbstractSnippet)
				fmt.Fprintf(&b, "   abstract: %s\n", snippet)
			}
			fmt.Fprintf(&b, "   document_id: %s\n", h.ID)
		}
		return textResult(b.String()), nil, nil
	})
}

func nonEmpty(values ...string) []string {
	var out []string
	for _, v := range values {
		if v = strings.TrimSpace(v); v != "" {
			out = append(out, v)
		}
	}
	return out
}

// ── set_tags ────────────────────────────────────────────────────────────

type setTagsArgs struct {
	DocumentID string   `json:"document_id" jsonschema:"the document to tag (see list_documents or search_library)"`
	Tags       []string `json:"tags,omitempty" jsonschema:"replace mode: the complete set of tag names for this document; any tag not listed is removed, and [] removes them all. Omit it to use add/remove instead"`
	Add        []string `json:"add,omitempty" jsonschema:"tag names to add, keeping the document's other tags"`
	Remove     []string `json:"remove,omitempty" jsonschema:"tag names to remove, keeping the document's other tags"`
}

func registerSetTags(server *mcp.Server) {
	mcp.AddTool(server, &mcp.Tool{
		Name: "set_tags",
		Description: "Change the tags on one of your documents. Use add and remove to change some tags while keeping the rest — the safe default. " +
			"Pass tags instead to replace the whole set with exactly that list. " +
			"Tag names match case-insensitively, so \"tee\" reuses an existing \"TEE\" tag; names that do not exist yet are created. " +
			"list_documents and get_document show a document's current tags, and list_tags shows every tag you have.",
	}, func(ctx context.Context, req *mcp.CallToolRequest, args setTagsArgs) (*mcp.CallToolResult, any, error) {
		user := userFromContext(ctx)
		if user == nil {
			return errResult("authentication required"), nil, nil
		}
		if strings.TrimSpace(args.DocumentID) == "" {
			return errResult("document_id is required"), nil, nil
		}
		replace := args.Tags != nil
		if replace && (len(args.Add) > 0 || len(args.Remove) > 0) {
			return errResult("pass either tags (replace the whole set) or add/remove, not both"), nil, nil
		}
		if !replace && len(args.Add) == 0 && len(args.Remove) == 0 {
			return errResult("nothing to change: pass add, remove, or tags"), nil, nil
		}
		doc, err := ownedDocument(user.Email, args.DocumentID)
		if err != nil {
			return errResult(err.Error()), nil, nil
		}

		current, err := db.ListTagsForDocument(user.Email, doc.ID)
		if err != nil {
			logging.Ctx(ctx).Errorf("mcp set_tags: ListTagsForDocument: %v", err)
			return errResult("failed to read the document's tags"), nil, nil
		}

		// The resulting set, keyed by lower-cased name so a name passed in a
		// different case still means the same tag.
		type entry struct{ id, name string }
		want := []entry{}
		has := map[string]bool{}
		addName := func(name string) error {
			name = strings.TrimSpace(name)
			if name == "" || has[strings.ToLower(name)] {
				return nil
			}
			tag, err := db.GetOrCreateTag(user.Email, name, "")
			if err != nil {
				return err
			}
			has[strings.ToLower(tag.Name)] = true
			has[strings.ToLower(name)] = true
			want = append(want, entry{tag.ID, tag.Name})
			return nil
		}
		removing := map[string]bool{}
		for _, r := range args.Remove {
			removing[strings.ToLower(strings.TrimSpace(r))] = true
		}

		if replace {
			for _, name := range args.Tags {
				if err := addName(name); err != nil {
					logging.Ctx(ctx).Errorf("mcp set_tags: GetOrCreateTag %q: %v", name, err)
					return errResult("failed to create tag " + name), nil, nil
				}
			}
		} else {
			for _, t := range current {
				if removing[strings.ToLower(t.Name)] || has[strings.ToLower(t.Name)] {
					continue
				}
				has[strings.ToLower(t.Name)] = true
				want = append(want, entry{t.ID, t.Name})
			}
			for _, name := range args.Add {
				if removing[strings.ToLower(strings.TrimSpace(name))] {
					continue
				}
				if err := addName(name); err != nil {
					logging.Ctx(ctx).Errorf("mcp set_tags: GetOrCreateTag %q: %v", name, err)
					return errResult("failed to create tag " + name), nil, nil
				}
			}
		}

		ids := make([]string, len(want))
		names := make([]string, len(want))
		for i, e := range want {
			ids[i], names[i] = e.id, e.name
		}
		if err := db.SetDocumentTags(doc.ID, ids); err != nil {
			logging.Ctx(ctx).Errorf("mcp set_tags: SetDocumentTags: %v", err)
			return errResult("failed to set tags"), nil, nil
		}

		title := documentTitle(doc)
		before := strings.Join(tagNames(current), ", ")
		if before == "" {
			before = "none"
		}
		if len(names) == 0 {
			return textResult(fmt.Sprintf("%q now has no tags (before: %s).", title, before)), nil, nil
		}
		return textResult(fmt.Sprintf("%q is now tagged: %s (before: %s).", title, strings.Join(names, ", "), before)), nil, nil
	})
}

// ── add_to_collection ───────────────────────────────────────────────────

type addToCollectionArgs struct {
	DocumentIDs []string `json:"document_ids" jsonschema:"the documents to file (see list_documents or search_library)"`
	Collection  string   `json:"collection" jsonschema:"the collection path, e.g. 'Thesis' or 'Thesis/Related Work'; every level that does not exist yet is created. Pass an empty string to remove the documents from their collection"`
}

func registerAddToCollection(server *mcp.Server) {
	mcp.AddTool(server, &mcp.Tool{
		Name: "add_to_collection",
		Description: "File one or more of your documents into a collection, creating the collection if needed. " +
			"Collections nest: pass a path like \"Thesis/Related Work\" to file into a sub-collection, and any level that does not exist yet is created. " +
			"Note that a document belongs to exactly one collection, so this moves it out of any collection it was in.",
	}, func(ctx context.Context, req *mcp.CallToolRequest, args addToCollectionArgs) (*mcp.CallToolResult, any, error) {
		user := userFromContext(ctx)
		if user == nil {
			return errResult("authentication required"), nil, nil
		}
		if len(args.DocumentIDs) == 0 {
			return errResult("document_ids is required"), nil, nil
		}
		collection := strings.TrimSpace(args.Collection)

		// Check every document before changing any, so a bad ID in the list
		// does not leave the batch half-applied.
		docs := make([]*db.Document, 0, len(args.DocumentIDs))
		for _, id := range args.DocumentIDs {
			doc, err := ownedDocument(user.Email, strings.TrimSpace(id))
			if err != nil {
				return errResult(err.Error()), nil, nil
			}
			docs = append(docs, doc)
		}

		// The same operation the web move dialog performs: every missing
		// level of the path is created, the row carries the path the
		// collection actually has rather than the string the agent sent, and
		// the collection id is written alongside it so id-based reads — its
		// counts, its listing, a collaborator's access — agree with the text.
		ids := make([]string, 0, len(docs))
		for _, doc := range docs {
			ids = append(ids, doc.ID)
		}
		res, err := library.FileDocuments(user.Email, ids, collection)
		if err != nil {
			logging.Ctx(ctx).Errorf("mcp add_to_collection: filing into %q: %v", collection, err)
			return errResult("failed to file the documents"), nil, nil
		}
		if collection == "" {
			msg := fmt.Sprintf("Removed %d document(s) from their collection.", res.Filed)
			if moved := movedFrom(docs, ""); moved != "" {
				msg += "\nThey were in: " + moved + "."
			}
			return textResult(msg), nil, nil
		}
		// Report the path the documents actually landed on, which is not
		// always the one that was asked for: a path that resolved to an
		// existing collection whose own name contains a separator lands on
		// that collection instead.
		var b strings.Builder
		fmt.Fprintf(&b, "Filed %d document(s) into %q.", res.Filed, res.Path)
		if moved := movedFrom(docs, res.Path); moved != "" {
			fmt.Fprintf(&b, "\nMoved out of: %s.", moved)
		}
		return textResult(b.String()), nil, nil
	})
}

// movedFrom summarises where filed documents used to be — "ML (2), TEE" —
// leaving out the ones already in the destination, so an agent can tell the
// user what a move took them out of and undo it if that was not meant.
func movedFrom(docs []*db.Document, dest string) string {
	counts := map[string]int{}
	var order []string
	for _, d := range docs {
		from := d.Collection
		if from == dest {
			continue
		}
		if from == "" {
			from = "no collection"
		}
		if counts[from] == 0 {
			order = append(order, from)
		}
		counts[from]++
	}
	parts := make([]string, 0, len(order))
	for _, from := range order {
		if counts[from] > 1 {
			parts = append(parts, fmt.Sprintf("%s (%d)", from, counts[from]))
		} else {
			parts = append(parts, from)
		}
	}
	return strings.Join(parts, ", ")
}
