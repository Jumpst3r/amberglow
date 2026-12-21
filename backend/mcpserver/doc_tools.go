package mcpserver

import (
	"context"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/Jumpst3r/amberglow/backend/authz"
	"github.com/Jumpst3r/amberglow/backend/bibgen"
	"github.com/Jumpst3r/amberglow/backend/conversation"
	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/dedup"
	"github.com/Jumpst3r/amberglow/backend/library"
	"github.com/Jumpst3r/amberglow/backend/logging"
	"github.com/Jumpst3r/amberglow/backend/rag"
	"github.com/Jumpst3r/amberglow/backend/user"
	"github.com/Jumpst3r/amberglow/backend/workerwake"
)

// registerDocumentTools adds the tools that read one paper in depth and the
// ones that act on the library's papers as citable records: the full record
// with notes and highlights, its text page by page, a bibliography export,
// and finding and merging duplicate copies.
func registerDocumentTools(server *mcp.Server) {
	registerGetDocument(server)
	registerExportCitations(server)
	registerFindDuplicates(server)
	registerMergeDocuments(server)
}

// readableDocument loads a document the caller may read — their own, or one
// in a collection shared with them — and the user id its chunks are indexed
// under. A trashed document is reported as such, so an agent knows to restore
// it rather than conclude it does not exist.
func readableDocument(callerEmail, docID string) (*db.Document, string, error) {
	docID = strings.TrimSpace(docID)
	if docID == "" {
		return nil, "", fmt.Errorf("document_id is required")
	}
	doc, err := db.GetDocument(docID)
	if err != nil || doc == nil {
		return nil, "", fmt.Errorf("document %s not found", docID)
	}
	// Someone else's paper goes through the lookup every document route
	// shares (db.DocumentAccess). It also refuses a trashed paper, which only
	// its owner is told about below: a collaborator cannot restore it.
	if doc.UserID != callerEmail && !db.DocumentAccess(authz.Subject{UserID: callerEmail}, doc.ID).CanRead() {
		return nil, "", fmt.Errorf("document %s not found", docID)
	}
	if doc.DeletedAt != nil {
		return nil, "", fmt.Errorf("document %s is in the trash; restore_documents brings it back", docID)
	}
	searchUserID, _, err := conversation.ResolveSearchScope(callerEmail, doc.ID, "")
	if err != nil {
		return nil, "", fmt.Errorf("document %s not found", docID)
	}
	return doc, searchUserID, nil
}

// ── get_document ────────────────────────────────────────────────────────

type getDocumentArgs struct {
	DocumentID string `json:"document_id" jsonschema:"the document to read (see list_documents or search_library)"`
	Pages      string `json:"pages,omitempty" jsonschema:"optional page or page range whose full text to include, e.g. '3' or '2-4' (at most 10 pages per call)"`
	Notes      *bool  `json:"notes,omitempty" jsonschema:"include the document's notes (default true)"`
	Highlights *bool  `json:"highlights,omitempty" jsonschema:"include your highlights and their comments (default true)"`
}

const (
	maxPagesPerCall = 10
	maxPageTextLen  = 60000
)

func registerGetDocument(server *mcp.Server) {
	mcp.AddTool(server, &mcp.Tool{
		Name: "get_document",
		Description: "Read one document in full: its complete citation record (title, authors, venue, year, DOI, pages, publisher, abstract), its collection and tags, its notes, your highlights with their comments, and — with pages — the text of specific pages. " +
			"Use it to read a paper's abstract or a particular section in context; use query_rag to find passages across the library.",
	}, func(ctx context.Context, req *mcp.CallToolRequest, args getDocumentArgs) (*mcp.CallToolResult, any, error) {
		caller := userFromContext(ctx)
		if caller == nil {
			return errResult("authentication required"), nil, nil
		}
		doc, searchUserID, err := readableDocument(caller.Email, args.DocumentID)
		if err != nil {
			return errResult(err.Error()), nil, nil
		}
		var pageFrom, pageTo int
		if p := strings.TrimSpace(args.Pages); p != "" {
			if pageFrom, pageTo, err = parsePageRange(p); err != nil {
				return errResult(err.Error()), nil, nil
			}
			if doc.PageCount > 0 && pageFrom > doc.PageCount {
				return errResult(fmt.Sprintf("the document has %d page(s)", doc.PageCount)), nil, nil
			}
		}

		var b strings.Builder
		fmt.Fprintf(&b, "%s\n", documentTitle(doc))
		field := func(label, v string) {
			if v = strings.TrimSpace(v); v != "" {
				fmt.Fprintf(&b, "%s: %s\n", label, v)
			}
		}
		field("Authors", doc.Authors)
		field("Venue", doc.Venue)
		field("Year", doc.PubYear)
		field("Volume", doc.Volume)
		field("Number", doc.Number)
		field("Pages", doc.Pages)
		field("Publisher", doc.Publisher)
		field("DOI", doc.DOI)
		field("Version", doc.Version)
		field("File", doc.FileName)
		// Another uploader's paper shows only collections the caller may see.
		shown := []db.Document{*doc}
		if err := db.ScopeDocumentCollections(caller.Email, shown); err == nil {
			field("Collection", shown[0].Collection)
		}
		if doc.CitationCount != nil {
			fmt.Fprintf(&b, "Citations: %d\n", *doc.CitationCount)
		}
		if doc.PageCount > 0 {
			fmt.Fprintf(&b, "Page count: %d\n", doc.PageCount)
		}
		if tags, err := db.ListTagsForDocument(caller.Email, doc.ID); err == nil && len(tags) > 0 {
			fmt.Fprintf(&b, "Tags: %s\n", strings.Join(tagNames(tags), ", "))
		}
		if doc.CitationKey != "" {
			fmt.Fprintf(&b, "Citation key: %s\n", doc.CitationKey)
		}
		fmt.Fprintf(&b, "document_id: %s\n", doc.ID)
		if a := strings.TrimSpace(doc.Abstract); a != "" {
			fmt.Fprintf(&b, "\n## Abstract\n%s\n", a)
		}

		if args.Notes == nil || *args.Notes {
			_, md, _, updated, err := db.GetDocumentNotes(doc.ID)
			if err != nil {
				logging.Ctx(ctx).Errorf("mcp get_document: notes: %v", err)
			} else if strings.TrimSpace(md) != "" {
				fmt.Fprintf(&b, "\n## Notes (updated %s)\n%s\n", updated.Format("2006-01-02"), strings.TrimSpace(md))
			}
		}
		if args.Highlights == nil || *args.Highlights {
			hs, err := db.ListHighlightsByDocument(doc.ID, caller.Email)
			if err != nil {
				logging.Ctx(ctx).Errorf("mcp get_document: highlights: %v", err)
			} else if len(hs) > 0 {
				fmt.Fprintf(&b, "\n## Your highlights (%d)\n", len(hs))
				for _, h := range hs {
					fmt.Fprintf(&b, "- p.%d: \"%s\"", h.PageNumber, strings.TrimSpace(h.SelectedText))
					if n := strings.TrimSpace(h.Note); n != "" {
						fmt.Fprintf(&b, " — note: %s", n)
					}
					b.WriteByte('\n')
				}
			}
		}

		if pageFrom > 0 {
			chunks, err := rag.FetchDocChunks(ctx, searchUserID, doc.ID)
			if err != nil {
				logging.Ctx(ctx).Errorf("mcp get_document: chunks: %v", err)
				return errResult("could not read the document text right now; try again shortly"), nil, nil
			}
			fmt.Fprintf(&b, "\n## Text of page(s) %s\n", args.Pages)
			written, total := 0, 0
			lastPage, lastHeading := -1, ""
			for _, c := range chunks {
				if c.Page < pageFrom || c.Page > pageTo {
					continue
				}
				if written >= maxPageTextLen {
					total++
					continue
				}
				if c.Page != lastPage {
					fmt.Fprintf(&b, "\n### Page %d\n", c.Page)
					lastPage, lastHeading = c.Page, ""
				}
				if c.SectionHeading != "" && c.SectionHeading != lastHeading {
					fmt.Fprintf(&b, "[%s]\n", c.SectionHeading)
					lastHeading = c.SectionHeading
				}
				b.WriteString(c.Text)
				b.WriteString("\n\n")
				written += len(c.Text)
				total++
			}
			if total == 0 {
				b.WriteString("(no indexed text on those pages)\n")
			} else if written >= maxPageTextLen {
				b.WriteString("\n(text truncated; ask for fewer pages)\n")
			}
		}
		return textResult(b.String()), nil, nil
	})
}

// parsePageRange reads "3" or "2-4" into an inclusive range.
func parsePageRange(s string) (int, int, error) {
	s = strings.ReplaceAll(s, " ", "")
	from, to := s, s
	if i := strings.IndexAny(s, "-\u2013"); i >= 0 {
		from, to = s[:i], strings.TrimLeft(s[i:], "-\u2013")
	}
	a, err1 := strconv.Atoi(from)
	b, err2 := strconv.Atoi(to)
	if err1 != nil || err2 != nil || a < 1 || b < a {
		return 0, 0, fmt.Errorf("pages %q is not a page or range such as '3' or '2-4'", s)
	}
	if b-a+1 > maxPagesPerCall {
		return 0, 0, fmt.Errorf("at most %d pages per call; ask for '%d-%d' first", maxPagesPerCall, a, a+maxPagesPerCall-1)
	}
	return a, b, nil
}

// ── export_citations ────────────────────────────────────────────────────

type exportCitationsArgs struct {
	DocumentIDs  []string `json:"document_ids,omitempty" jsonschema:"export these documents"`
	Collection   string   `json:"collection,omitempty" jsonschema:"or: export a collection by path, including its sub-collections"`
	CollectionID string   `json:"collection_id,omitempty" jsonschema:"or: export a collection by collection_id, including its sub-collections"`
	Tag          string   `json:"tag,omitempty" jsonschema:"or: export every document carrying this tag"`
	Format       string   `json:"format,omitempty" jsonschema:"bibtex (default), ris, or csl (CSL-JSON)"`
}

// maxExportChars keeps a bibliography inside what an agent can read back in
// one tool result; anything bigger is better exported from the web library.
const maxExportChars = 80000

func registerExportCitations(server *mcp.Server) {
	mcp.AddTool(server, &mcp.Tool{
		Name: "export_citations",
		Description: "Export a bibliography of your own documents as BibTeX (default), RIS or CSL-JSON — the same records and stable cite keys the web library exports. " +
			"Choose what to export with exactly one of document_ids, collection (path), collection_id, or tag; with none, the whole library is exported. " +
			"Fix a record first with update_document_metadata if an entry is wrong.",
	}, func(ctx context.Context, req *mcp.CallToolRequest, args exportCitationsArgs) (*mcp.CallToolResult, any, error) {
		caller := userFromContext(ctx)
		if caller == nil {
			return errResult("authentication required"), nil, nil
		}
		format, ok := bibgen.ParseFormat(args.Format)
		if !ok {
			return errResult("unsupported format; expected one of " + bibgen.SupportedFormats), nil, nil
		}
		selectors := 0
		for _, set := range []bool{len(args.DocumentIDs) > 0, strings.TrimSpace(args.Collection) != "", strings.TrimSpace(args.CollectionID) != "", strings.TrimSpace(args.Tag) != ""} {
			if set {
				selectors++
			}
		}
		if selectors > 1 {
			return errResult("pass only one of document_ids, collection, collection_id or tag"), nil, nil
		}

		var docs []db.Document
		var err error
		scope := "your library"
		switch {
		case len(args.DocumentIDs) > 0:
			docs, err = db.ListDocumentsForCitationByIDs(caller.Email, args.DocumentIDs)
			scope = "the selected documents"
		case strings.TrimSpace(args.Tag) != "":
			tag, terr := resolveTag(caller.Email, args.Tag)
			if terr != nil {
				return errResult(terr.Error()), nil, nil
			}
			docs, err = db.ListDocumentsForCitationByTag(caller.Email, tag.ID)
			scope = fmt.Sprintf("tag %q", tag.Name)
		case strings.TrimSpace(args.Collection) != "" || strings.TrimSpace(args.CollectionID) != "":
			ref := strings.TrimSpace(args.CollectionID)
			if ref == "" {
				ref = strings.TrimSpace(args.Collection)
			}
			col, rerr := library.Resolve(caller.Email, ref)
			if rerr != nil || col == nil {
				return errResult(fmt.Sprintf("no collection of yours named %q", ref)), nil, nil
			}
			docs, err = db.ListDocumentsForCitationBySubtree(caller.Email, col.ID)
			scope = fmt.Sprintf("collection %q", library.PathOf(caller.Email, col.ID))
		default:
			docs, err = db.ListDocumentsForCitationByUser(caller.Email)
		}
		if err != nil {
			logging.Ctx(ctx).Errorf("mcp export_citations: %v", err)
			return errResult("failed to load the documents"), nil, nil
		}
		if len(docs) == 0 {
			return textResult(fmt.Sprintf("Nothing to export from %s (only your own, untrashed documents are exported).", scope)), nil, nil
		}
		user.AssignCitationKeys(caller.Email, docs)
		out, err := bibgen.Render(bibgen.FromDocuments(docs), format)
		if err != nil {
			logging.Ctx(ctx).Errorf("mcp export_citations: render: %v", err)
			return errResult("failed to render the bibliography"), nil, nil
		}
		if len(out) > maxExportChars {
			return errResult(fmt.Sprintf("the bibliography for %s is %d characters, too large to return in one result; export a smaller collection, a tag, or a list of document_ids", scope, len(out))), nil, nil
		}
		return textResult(fmt.Sprintf("%d entr(ies) from %s, format %s:\n\n%s", len(docs), scope, format, out)), nil, nil
	})
}

// ── find_duplicates ─────────────────────────────────────────────────────

type findDuplicatesArgs struct{}

// duplicateGroup is a set of documents judged to be the same work.
type duplicateGroup struct {
	docs   []db.Document
	reason string
}

func registerFindDuplicates(server *mcp.Server) {
	mcp.AddTool(server, &mcp.Tool{
		Name: "find_duplicates",
		Description: "Find documents in your library that are copies of the same paper: the same DOI, the same title and first author, or ones the import check already flagged. " +
			"Each group lists every copy with what differs between them (pages, chunks, version, collection, tags). " +
			"Resolve a group with merge_documents, which keeps one copy and trashes the rest. Report the groups to the user before merging.",
	}, func(ctx context.Context, req *mcp.CallToolRequest, _ findDuplicatesArgs) (*mcp.CallToolResult, any, error) {
		caller := userFromContext(ctx)
		if caller == nil {
			return errResult("authentication required"), nil, nil
		}
		all, err := db.ListDocumentsByUserID(caller.Email)
		if err != nil {
			logging.Ctx(ctx).Errorf("mcp find_duplicates: %v", err)
			return errResult("failed to list documents"), nil, nil
		}
		var own []db.Document
		for _, d := range all {
			if d.UserID == caller.Email {
				own = append(own, d)
			}
		}
		groups := groupDuplicates(own)
		if len(groups) == 0 {
			return textResult(fmt.Sprintf("No duplicates among your %d document(s).", len(own))), nil, nil
		}
		tags, _ := db.ListTagsForDocuments(caller.Email, documentIDs(own))

		var b strings.Builder
		fmt.Fprintf(&b, "%d group(s) of duplicates:\n", len(groups))
		for i, g := range groups {
			fmt.Fprintf(&b, "\n%d. %s — %d copies, matched on %s\n", i+1, documentTitle(&g.docs[0]), len(g.docs), g.reason)
			for _, d := range g.docs {
				pages := "?"
				if d.PageCount > 0 {
					pages = strconv.Itoa(d.PageCount)
				}
				fmt.Fprintf(&b, "   - %s | file %s | %s pages, %d chunks", d.ID, d.FileName, pages, d.ChunkCount)
				if d.Version != "" {
					fmt.Fprintf(&b, " | version %s", d.Version)
				}
				if d.Collection != "" {
					fmt.Fprintf(&b, " | in %s", d.Collection)
				}
				if t := tags[d.ID]; len(t) > 0 {
					fmt.Fprintf(&b, " | tags %s", strings.Join(tagNames(t), ", "))
				}
				fmt.Fprintf(&b, " | added %s\n", d.CreatedAt.Format("2006-01-02"))
			}
		}
		return textResult(b.String()), nil, nil
	})
}

// groupDuplicates clusters documents that are the same work, by DOI, by
// normalised title with an overlapping first author, and by the advisory
// flag the post-ingestion check sets. Linear in the library size: exact keys
// rather than pairwise fuzzy scores, since a library of thousands is
// listed on every call.
func groupDuplicates(docs []db.Document) []duplicateGroup {
	parent := make([]int, len(docs))
	reason := make(map[int]string)
	for i := range parent {
		parent[i] = i
	}
	find := func(i int) int {
		for parent[i] != i {
			parent[i] = parent[parent[i]]
			i = parent[i]
		}
		return i
	}
	union := func(a, b int, why string) {
		ra, rb := find(a), find(b)
		if ra == rb {
			return
		}
		parent[rb] = ra
		if reason[ra] == "" {
			reason[ra] = why
		} else if !strings.Contains(reason[ra], why) {
			reason[ra] += ", " + why
		}
		if r := reason[rb]; r != "" && !strings.Contains(reason[ra], r) {
			reason[ra] += ", " + r
		}
	}

	byID := map[string]int{}
	byDOI := map[string]int{}
	byTitle := map[string][]int{}
	for i, d := range docs {
		byID[d.ID] = i
		if doi := strings.ToLower(strings.TrimSpace(d.DOI)); doi != "" {
			if j, ok := byDOI[doi]; ok {
				union(j, i, "DOI")
			} else {
				byDOI[doi] = i
			}
		}
		if t := dedup.NormaliseTitle(d.Description); len(t) >= 12 {
			for _, j := range byTitle[t] {
				if sameFirstAuthor(docs[j].Authors, d.Authors) {
					union(j, i, "title and first author")
					break
				}
			}
			byTitle[t] = append(byTitle[t], i)
		}
	}
	for i, d := range docs {
		if d.PossibleDuplicateOf != nil {
			if j, ok := byID[*d.PossibleDuplicateOf]; ok {
				union(j, i, "import check ("+d.PossibleDuplicateSignal+")")
			}
		}
	}

	members := map[int][]int{}
	for i := range docs {
		r := find(i)
		members[r] = append(members[r], i)
	}
	var out []duplicateGroup
	for r, idx := range members {
		if len(idx) < 2 {
			continue
		}
		sort.Slice(idx, func(a, b int) bool { return docs[idx[a]].CreatedAt.Before(docs[idx[b]].CreatedAt) })
		g := duplicateGroup{reason: reason[r]}
		for _, i := range idx {
			g.docs = append(g.docs, docs[i])
		}
		out = append(out, g)
	}
	sort.Slice(out, func(a, b int) bool {
		return strings.ToLower(documentTitle(&out[a].docs[0])) < strings.ToLower(documentTitle(&out[b].docs[0]))
	})
	return out
}

// sameFirstAuthor reports whether two author strings share a first author
// surname, or either has none to compare (the title then carries the match).
func sameFirstAuthor(a, b string) bool {
	sa, sb := dedup.SplitAuthors(a), dedup.SplitAuthors(b)
	if len(sa) == 0 || len(sb) == 0 {
		return true
	}
	return strings.EqualFold(dedup.SurnameOf(sa[0]), dedup.SurnameOf(sb[0]))
}

// ── merge_documents ─────────────────────────────────────────────────────

type mergeDocumentsArgs struct {
	KeepID       string   `json:"keep_id" jsonschema:"the copy to keep"`
	DuplicateIDs []string `json:"duplicate_ids" jsonschema:"the copies to fold into it and move to the trash"`
	Force        bool     `json:"force,omitempty" jsonschema:"set true to merge even when a duplicate has highlights or notes of its own; those stay with the trashed copy (restorable) rather than moving, because highlights are anchored to that copy's PDF"`
}

// mergeableFields are the citation fields a merge fills on the kept copy
// when it has none and a duplicate does.
var mergeableFields = []struct {
	column string
	get    func(*db.Document) string
}{
	{"doi", func(d *db.Document) string { return d.DOI }},
	{"venue", func(d *db.Document) string { return d.Venue }},
	{"pub_year", func(d *db.Document) string { return d.PubYear }},
	{"pages", func(d *db.Document) string { return d.Pages }},
	{"volume", func(d *db.Document) string { return d.Volume }},
	{"number", func(d *db.Document) string { return d.Number }},
	{"publisher", func(d *db.Document) string { return d.Publisher }},
	{"abstract", func(d *db.Document) string { return d.Abstract }},
	{"authors", func(d *db.Document) string { return d.Authors }},
}

func registerMergeDocuments(server *mcp.Server) {
	mcp.AddTool(server, &mcp.Tool{
		Name: "merge_documents",
		Description: "Merge duplicate copies of one paper into a single document. The kept copy gains every tag the duplicates carry and any citation field (DOI, venue, year, pages, abstract, …) it is missing; the duplicates then go to the trash, restorable with restore_documents. " +
			"A duplicate with its own highlights or notes is refused unless force=true, because those cannot move to a different PDF. Use find_duplicates to find candidates, and confirm with the user which copy to keep.",
	}, func(ctx context.Context, req *mcp.CallToolRequest, args mergeDocumentsArgs) (*mcp.CallToolResult, any, error) {
		caller := userFromContext(ctx)
		if caller == nil {
			return errResult("authentication required"), nil, nil
		}
		if len(args.DuplicateIDs) == 0 {
			return errResult("duplicate_ids is required"), nil, nil
		}
		keep, err := ownedDocument(caller.Email, strings.TrimSpace(args.KeepID))
		if err != nil {
			return errResult(err.Error()), nil, nil
		}
		var dups []*db.Document
		seen := map[string]bool{keep.ID: true}
		for _, id := range args.DuplicateIDs {
			id = strings.TrimSpace(id)
			if seen[id] {
				if id == keep.ID {
					return errResult("keep_id cannot also be a duplicate"), nil, nil
				}
				continue
			}
			seen[id] = true
			d, err := ownedDocument(caller.Email, id)
			if err != nil {
				return errResult(err.Error()), nil, nil
			}
			dups = append(dups, d)
		}

		// Refuse before changing anything if annotations would be stranded.
		if !args.Force {
			var blocked []string
			for _, d := range dups {
				hs, _ := db.ListHighlightsByDocumentAllUsers(d.ID)
				_, md, _, _, _ := db.GetDocumentNotes(d.ID)
				if len(hs) > 0 || strings.TrimSpace(md) != "" {
					blocked = append(blocked, fmt.Sprintf("%s (%d highlight(s)%s)", d.ID, len(hs), map[bool]string{true: ", notes", false: ""}[strings.TrimSpace(md) != ""]))
				}
			}
			if len(blocked) > 0 {
				return errResult("not merged: these duplicates carry annotations that would stay with the trashed copy: " + strings.Join(blocked, "; ") +
					". Keep that copy instead, or pass force=true to merge anyway (the trashed copy stays restorable)."), nil, nil
			}
		}

		// Tags: the union, in the kept copy's order first.
		keepTags, err := db.ListTagsForDocument(caller.Email, keep.ID)
		if err != nil {
			return errResult("failed to read tags"), nil, nil
		}
		tagIDs := []string{}
		have := map[string]bool{}
		for _, t := range keepTags {
			have[t.ID] = true
			tagIDs = append(tagIDs, t.ID)
		}
		var gained []string
		for _, d := range dups {
			ts, _ := db.ListTagsForDocument(caller.Email, d.ID)
			for _, t := range ts {
				if !have[t.ID] {
					have[t.ID] = true
					tagIDs = append(tagIDs, t.ID)
					gained = append(gained, t.Name)
				}
			}
		}
		if len(gained) > 0 {
			if err := db.SetDocumentTags(keep.ID, tagIDs); err != nil {
				logging.Ctx(ctx).Errorf("mcp merge_documents: SetDocumentTags: %v", err)
				return errResult("failed to merge tags; nothing was trashed"), nil, nil
			}
		}

		// Citation fields the kept copy lacks.
		fill := map[string]string{}
		for _, f := range mergeableFields {
			if strings.TrimSpace(f.get(keep)) != "" {
				continue
			}
			for _, d := range dups {
				if v := strings.TrimSpace(f.get(d)); v != "" {
					fill[f.column] = v
					break
				}
			}
		}
		if len(fill) > 0 {
			if err := db.UpdateDocumentFields(keep.ID, fill); err != nil {
				logging.Ctx(ctx).Errorf("mcp merge_documents: UpdateDocumentFields: %v", err)
				return errResult("failed to merge metadata; nothing was trashed"), nil, nil
			}
			if v, ok := fill["authors"]; ok {
				if err := db.ReplaceCreatorsKeepingDisplay(keep.ID, bibgen.CreatorsFromAuthorString(v, db.CreatorSourceUser)); err != nil {
					logging.Ctx(ctx).Errorf("mcp merge_documents: creators: %v", err)
				}
				if err := db.EnqueuePayloadUpdate(keep.ID, "authors", v); err != nil {
					logging.Ctx(ctx).Errorf("mcp merge_documents: payload: %v", err)
				}
			}
		}

		var trashed []string
		for _, d := range dups {
			if err := db.SoftDeleteDocument(d.ID, caller.Email); err != nil {
				logging.Ctx(ctx).Errorf("mcp merge_documents: SoftDeleteDocument %s: %v", d.ID, err)
				return errResult(fmt.Sprintf("merged into %s, but failed to trash %s; trash it with trash_documents", keep.ID, d.ID)), nil, nil
			}
			if err := db.EnqueuePayloadUpdate(d.ID, "deleted", "true"); err != nil {
				logging.Ctx(ctx).Errorf("mcp merge_documents: EnqueuePayloadUpdate %s: %v", d.ID, err)
			}
			// The kept copy is no longer anyone's duplicate.
			if d.PossibleDuplicateOf != nil {
				_ = db.ClearPossibleDuplicate(d.ID, caller.Email)
			}
			trashed = append(trashed, d.ID)
		}
		if keep.PossibleDuplicateOf != nil {
			_ = db.ClearPossibleDuplicate(keep.ID, caller.Email)
		}
		workerwake.Notify()

		var b strings.Builder
		fmt.Fprintf(&b, "Merged %d duplicate(s) into %q (%s).\n", len(trashed), documentTitle(keep), keep.ID)
		if len(gained) > 0 {
			fmt.Fprintf(&b, "Tags added to the kept copy: %s.\n", strings.Join(gained, ", "))
		}
		if len(fill) > 0 {
			cols := make([]string, 0, len(fill))
			for c := range fill {
				cols = append(cols, c)
			}
			sort.Strings(cols)
			fmt.Fprintf(&b, "Fields filled in from the duplicates: %s.\n", strings.Join(cols, ", "))
		}
		fmt.Fprintf(&b, "Moved to the trash (restorable with restore_documents): %s.\n", strings.Join(trashed, ", "))
		return textResult(b.String()), nil, nil
	})
}
