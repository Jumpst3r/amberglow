package mcpserver

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/Jumpst3r/amberglow/backend/bibgen"
	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/library"
	"github.com/Jumpst3r/amberglow/backend/logging"
	"github.com/Jumpst3r/amberglow/backend/workerwake"
)

// registerOrganizeTools adds the tools that reshape a library rather than read
// from it: the collection tree itself, the metadata on a paper, and the trash.
//
// Filing a paper into a collection was already possible, but the collection it
// was filed into could only ever be created — never renamed, re-nested or
// removed — so an agent asked to tidy a library could add to the mess and
// nothing else. These close that gap, on the same operations the web library
// performs (see package library), so an agent and a person reorganizing the
// same library leave it in the same state.
func registerOrganizeTools(server *mcp.Server) {
	registerCreateCollection(server)
	registerRenameCollection(server)
	registerMoveCollection(server)
	registerDeleteCollection(server)
	registerUpdateDocumentMetadata(server)
	registerTrashDocuments(server)
	registerRestoreDocuments(server)
	registerListTrash(server)
}

// collectionError turns the reshaping failures into a message an agent can act
// on — a different name, a different parent — rather than "failed".
func collectionError(action string, err error) *mcp.CallToolResult {
	var nameErr *library.NameError
	switch {
	case errors.As(err, &nameErr):
		return errResult(nameErr.Error())
	case errors.Is(err, library.ErrNotFound):
		return errResult("collection not found in your library")
	case errors.Is(err, library.ErrNameTaken):
		return errResult("a collection with that name already exists there; pick another name")
	case errors.Is(err, db.ErrCollectionCycle),
		errors.Is(err, db.ErrCollectionTooDeep),
		errors.Is(err, db.ErrCollectionNameTaken):
		return errResult(err.Error())
	}
	logging.Errorf("mcp %s: %v", action, err)
	return errResult("failed to " + action)
}

// ── create_collection ───────────────────────────────────────────────────

type createCollectionArgs struct {
	Path string `json:"path" jsonschema:"the collection to create, as a path: 'Thesis' for a top-level collection, 'Thesis/Related Work' for one nested inside it. Every level that does not exist yet is created"`
}

func registerCreateCollection(server *mcp.Server) {
	mcp.AddTool(server, &mcp.Tool{
		Name: "create_collection",
		Description: "Create an empty collection, or a whole branch of nested ones. " +
			"Collections nest, and a path names the whole way down: \"Thesis/Related Work/Seminal\" creates all three levels in one call if none of them exist. " +
			"Creating a collection that is already there is not an error — it returns the existing one — so this is safe to call before filing papers with add_to_collection. " +
			"A collection's own name cannot contain \"/\": that is what nesting is for.",
	}, func(ctx context.Context, req *mcp.CallToolRequest, args createCollectionArgs) (*mcp.CallToolResult, any, error) {
		user := userFromContext(ctx)
		if user == nil {
			return errResult("authentication required"), nil, nil
		}

		col, path, err := library.CreatePath(user.Email, args.Path)
		if err != nil {
			return collectionError("create the collection", err), nil, nil
		}
		return textResult(fmt.Sprintf("Collection %q is ready.\ncollection_id: %s", path, col.ID)), nil, nil
	})
}

// ── rename_collection ───────────────────────────────────────────────────

type renameCollectionArgs struct {
	Collection string `json:"collection" jsonschema:"the collection to rename, by path ('Thesis/Related Work') or by collection_id from list_collections"`
	NewName    string `json:"new_name" jsonschema:"the collection's new name — one level only, without any '/'. A rename never moves the collection: use move_collection for that"`
}

func registerRenameCollection(server *mcp.Server) {
	mcp.AddTool(server, &mcp.Tool{
		Name: "rename_collection",
		Description: "Rename one of your collections, leaving it exactly where it sits in the tree. " +
			"Everything nested inside it comes along: the papers it holds and the sub-collections below it keep their contents and are re-filed under the new name. " +
			"new_name replaces only the collection's own name, so renaming \"Thesis/Related Work\" to \"Prior Art\" gives \"Thesis/Prior Art\".",
	}, func(ctx context.Context, req *mcp.CallToolRequest, args renameCollectionArgs) (*mcp.CallToolResult, any, error) {
		user := userFromContext(ctx)
		if user == nil {
			return errResult("authentication required"), nil, nil
		}
		if strings.TrimSpace(args.Collection) == "" {
			return errResult("collection is required"), nil, nil
		}

		res, err := library.Rename(user.Email, args.Collection, args.NewName)
		if err != nil {
			return collectionError("rename the collection", err), nil, nil
		}
		return textResult(fmt.Sprintf(
			"Renamed to %q. %d document(s) were re-filed under the new path.", res.Path, res.Updated,
		)), nil, nil
	})
}

// ── move_collection ─────────────────────────────────────────────────────

type moveCollectionArgs struct {
	Collection string `json:"collection" jsonschema:"the collection to move, by path or by collection_id from list_collections"`
	// Required rather than optional: an omitted destination would silently
	// mean "the top level", which is a move nobody asked for.
	NewParent string `json:"new_parent" jsonschema:"the collection to move it into, by path or collection_id — or an empty string to move it to the top level"`
}

func registerMoveCollection(server *mcp.Server) {
	mcp.AddTool(server, &mcp.Tool{
		Name: "move_collection",
		Description: "Re-nest one of your collections: move it inside another collection, or back to the top level with an empty new_parent. " +
			"The whole subtree moves with it — its papers and its sub-collections keep their contents and are re-filed under the new path. " +
			"A collection cannot be moved inside itself or one of its own descendants, and collections cannot nest more than 8 levels deep; either is reported back rather than applied. " +
			"To change a collection's name instead of its place, use rename_collection.",
	}, func(ctx context.Context, req *mcp.CallToolRequest, args moveCollectionArgs) (*mcp.CallToolResult, any, error) {
		user := userFromContext(ctx)
		if user == nil {
			return errResult("authentication required"), nil, nil
		}
		if strings.TrimSpace(args.Collection) == "" {
			return errResult("collection is required"), nil, nil
		}

		var parentID *string
		if dest := strings.TrimSpace(args.NewParent); dest != "" {
			parent, err := library.Resolve(user.Email, dest)
			if err != nil {
				logging.Ctx(ctx).Errorf("mcp move_collection: resolving %q: %v", dest, err)
				return errResult("failed to move the collection"), nil, nil
			}
			if parent == nil {
				return errResult(fmt.Sprintf("no collection of yours named %q — create it first with create_collection", dest)), nil, nil
			}
			parentID = &parent.ID
		}

		res, err := library.Move(user.Email, args.Collection, parentID)
		if err != nil {
			return collectionError("move the collection", err), nil, nil
		}
		if parentID == nil {
			return textResult(fmt.Sprintf(
				"Moved to the top level as %q. %d document(s) were re-filed under the new path.", res.Path, res.Updated,
			)), nil, nil
		}
		return textResult(fmt.Sprintf(
			"Moved to %q. %d document(s) were re-filed under the new path.", res.Path, res.Updated,
		)), nil, nil
	})
}

// ── delete_collection ───────────────────────────────────────────────────

type deleteCollectionArgs struct {
	Collection     string `json:"collection" jsonschema:"the collection to delete, by path or by collection_id from list_collections"`
	TrashDocuments bool   `json:"trash_documents,omitempty" jsonschema:"set true to send the papers filed directly in it to the trash as well; by default they are kept and moved up into the parent collection"`
}

func registerDeleteCollection(server *mcp.Server) {
	mcp.AddTool(server, &mcp.Tool{
		Name: "delete_collection",
		Description: "Delete one of your collections. By default nothing is lost: the papers filed directly in it move up into its parent collection (or out of every collection, when it was top-level), and the collections nested inside it move up to take its place. " +
			"Pass trash_documents=true to send those papers to the trash instead — recoverable with restore_documents until the retention window closes. " +
			"Use this to flatten a level of the tree; to empty a collection without deleting it, move its papers with add_to_collection instead.",
	}, func(ctx context.Context, req *mcp.CallToolRequest, args deleteCollectionArgs) (*mcp.CallToolResult, any, error) {
		user := userFromContext(ctx)
		if user == nil {
			return errResult("authentication required"), nil, nil
		}
		if strings.TrimSpace(args.Collection) == "" {
			return errResult("collection is required"), nil, nil
		}

		policy := library.LiftDocuments
		if args.TrashDocuments {
			policy = library.TrashDocuments
		}
		path := library.PathOf(user.Email, args.Collection)

		res, err := library.Delete(user.Email, args.Collection, policy)
		if err != nil {
			return collectionError("delete the collection", err), nil, nil
		}

		var b strings.Builder
		fmt.Fprintf(&b, "Deleted the collection %q.\n", path)
		switch {
		case res.Trashed > 0:
			fmt.Fprintf(&b, "%d paper(s) went to the trash; restore_documents brings them back.\n", res.Trashed)
		case res.Moved > 0 && res.MovedTo != "":
			fmt.Fprintf(&b, "%d paper(s) moved up into %q.\n", res.Moved, res.MovedTo)
		case res.Moved > 0:
			fmt.Fprintf(&b, "%d paper(s) are no longer in any collection; they are still in your library and still searchable.\n", res.Moved)
		default:
			b.WriteString("It held no papers of its own.\n")
		}
		if len(res.Promoted) > 0 {
			fmt.Fprintf(&b, "Its sub-collections took its place: %s.\n", strings.Join(res.Promoted, ", "))
		}
		if res.Failed > 0 {
			fmt.Fprintf(&b, "%d paper(s) could not be moved and are still filed under the old path.\n", res.Failed)
		}
		return textResult(b.String()), nil, nil
	})
}

// ── update_document_metadata ────────────────────────────────────────────

// Every field is a pointer so that "leave this alone" and "clear this" are
// different requests: an agent correcting a year must not have to resend a
// title it never looked at, and an agent clearing a wrong DOI must be able to.
type updateDocumentMetadataArgs struct {
	DocumentID string  `json:"document_id" jsonschema:"the document to correct (see list_documents or search_library)"`
	Title      *string `json:"title,omitempty" jsonschema:"the paper's title — this is the field list_documents prints as Description"`
	Authors    *string `json:"authors,omitempty" jsonschema:"comma-separated author names, in citation order"`
	Venue      *string `json:"venue,omitempty" jsonschema:"the journal, conference or publisher venue"`
	Year       *string `json:"year,omitempty" jsonschema:"publication year, e.g. '2017'"`
	DOI        *string `json:"doi,omitempty" jsonschema:"the DOI, without the https://doi.org/ prefix"`
	Publisher  *string `json:"publisher,omitempty" jsonschema:"publisher name"`
	Volume     *string `json:"volume,omitempty" jsonschema:"volume number"`
	Number     *string `json:"number,omitempty" jsonschema:"issue number"`
	Pages      *string `json:"pages,omitempty" jsonschema:"page range, e.g. '31-42'"`
	Abstract   *string `json:"abstract,omitempty" jsonschema:"the paper's abstract"`
	Version    *string `json:"version,omitempty" jsonschema:"version or edition string, e.g. 'v2' or 'preprint'"`
}

func registerUpdateDocumentMetadata(server *mcp.Server) {
	mcp.AddTool(server, &mcp.Tool{
		Name: "update_document_metadata",
		Description: "Correct the metadata on one of your documents — its title, authors, venue, year, DOI and the rest of the citation fields. " +
			"Only the fields you pass are changed; a field you pass as an empty string is cleared. " +
			"This is the library's own record of the paper, so every correction shows up immediately in list_documents, in search_library, and in every citation exported from the library. " +
			"To change which collection a paper is in, use add_to_collection instead.",
	}, func(ctx context.Context, req *mcp.CallToolRequest, args updateDocumentMetadataArgs) (*mcp.CallToolResult, any, error) {
		user := userFromContext(ctx)
		if user == nil {
			return errResult("authentication required"), nil, nil
		}
		if strings.TrimSpace(args.DocumentID) == "" {
			return errResult("document_id is required"), nil, nil
		}
		doc, err := ownedDocument(user.Email, strings.TrimSpace(args.DocumentID))
		if err != nil {
			return errResult(err.Error()), nil, nil
		}

		fields := map[string]string{}
		set := func(column string, value *string) {
			if value != nil {
				fields[column] = strings.TrimSpace(*value)
			}
		}
		set("description", args.Title)
		set("authors", args.Authors)
		set("venue", args.Venue)
		set("pub_year", args.Year)
		set("doi", args.DOI)
		set("publisher", args.Publisher)
		set("volume", args.Volume)
		set("number", args.Number)
		set("pages", args.Pages)
		set("abstract", args.Abstract)
		set("version", args.Version)

		if len(fields) == 0 {
			return errResult("nothing to update: pass at least one field to change"), nil, nil
		}

		// Validate before writing anything, and store the normalised form:
		// these values feed every citation the library exports.
		var invalid []string
		normalize := func(column string, fn func(string) (string, error)) {
			v, ok := fields[column]
			if !ok {
				return
			}
			out, err := fn(v)
			if err != nil {
				invalid = append(invalid, err.Error())
				return
			}
			fields[column] = out
		}
		normalize("pub_year", normalizeYear)
		normalize("doi", normalizeDOI)
		normalize("pages", normalizePages)
		for _, limit := range []struct {
			column string
			max    int
		}{
			{"description", 1000}, {"authors", 5000}, {"venue", 500}, {"publisher", 300},
			{"volume", 50}, {"number", 50}, {"version", 200}, {"abstract", 20000},
		} {
			if v, ok := fields[limit.column]; ok {
				if err := checkLength(limit.column, v, limit.max); err != nil {
					invalid = append(invalid, err.Error())
				}
			}
		}
		if len(invalid) > 0 {
			return errResult("nothing was changed: " + strings.Join(invalid, "; ")), nil, nil
		}

		if err := db.UpdateDocumentFields(doc.ID, fields); err != nil {
			logging.Ctx(ctx).Errorf("mcp update_document_metadata: UpdateDocumentFields %s: %v", doc.ID, err)
			return errResult("failed to update the document"), nil, nil
		}

		// The structured creator rows outrank the display string in every
		// export, so an edit to the names has to rewrite them too — otherwise
		// the correction appears to do nothing in the bibliography. The
		// display string is left exactly as it was sent: it is what the rows
		// were parsed out of.
		if authors, ok := fields["authors"]; ok {
			derived := bibgen.CreatorsFromAuthorString(authors, db.CreatorSourceUser)
			if err := db.ReplaceCreatorsKeepingDisplay(doc.ID, derived); err != nil {
				logging.Ctx(ctx).Errorf("mcp update_document_metadata: ReplaceCreatorsKeepingDisplay %s: %v", doc.ID, err)
			}
		}

		// Sync the fields retrieval reads off the Qdrant payload, through the
		// same queue the web editor uses so the call returns immediately.
		enqueued := false
		for _, key := range []string{"description", "authors"} {
			if v, ok := fields[key]; ok {
				if err := db.EnqueuePayloadUpdate(doc.ID, key, v); err != nil {
					logging.Ctx(ctx).Errorf("mcp update_document_metadata: EnqueuePayloadUpdate %s %s: %v", doc.ID, key, err)
				} else {
					enqueued = true
				}
			}
		}
		if enqueued {
			workerwake.Notify()
		}

		changed := make([]string, 0, len(fields))
		for _, key := range []string{"description", "authors", "venue", "pub_year", "doi", "publisher", "volume", "number", "pages", "abstract", "version"} {
			if _, ok := fields[key]; ok {
				changed = append(changed, key)
			}
		}
		title := doc.Description
		if v, ok := fields["description"]; ok && v != "" {
			title = v
		}
		if title == "" {
			title = doc.FileName
		}
		return textResult(fmt.Sprintf("Updated %s on %q.", strings.Join(changed, ", "), title)), nil, nil
	})
}

// ── trash_documents ─────────────────────────────────────────────────────

type trashDocumentsArgs struct {
	DocumentIDs []string `json:"document_ids" jsonschema:"the documents to move to the trash (see list_documents or search_library)"`
}

func registerTrashDocuments(server *mcp.Server) {
	mcp.AddTool(server, &mcp.Tool{
		Name: "trash_documents",
		Description: "Move one or more of your documents to the trash. They leave the library and stop turning up in search and in generated answers, but nothing is destroyed: their highlights, notes, tags and collection are kept, and restore_documents brings them back until the retention window closes and the trash is reaped. " +
			"Use it for duplicates and papers that no longer belong — and say which papers you are trashing, since the owner may not have meant all of them.",
	}, func(ctx context.Context, req *mcp.CallToolRequest, args trashDocumentsArgs) (*mcp.CallToolResult, any, error) {
		user := userFromContext(ctx)
		if user == nil {
			return errResult("authentication required"), nil, nil
		}
		if len(args.DocumentIDs) == 0 {
			return errResult("document_ids is required"), nil, nil
		}

		// Check every document before trashing any, so a bad id in the list
		// does not leave the batch half-applied.
		docs := make([]*db.Document, 0, len(args.DocumentIDs))
		for _, id := range args.DocumentIDs {
			doc, err := ownedDocument(user.Email, strings.TrimSpace(id))
			if err != nil {
				return errResult(err.Error()), nil, nil
			}
			docs = append(docs, doc)
		}

		var trashed []string
		for _, doc := range docs {
			if err := db.SoftDeleteDocument(doc.ID, user.Email); err != nil {
				logging.Ctx(ctx).Errorf("mcp trash_documents: SoftDeleteDocument %s: %v", doc.ID, err)
				return errResult("failed to trash document " + doc.ID), nil, nil
			}
			// The chunks stay in Qdrant until the reaper runs, so retrieval
			// has to be told to skip them — otherwise a trashed paper keeps
			// turning up as a source.
			if err := db.EnqueuePayloadUpdate(doc.ID, "deleted", "true"); err != nil {
				logging.Ctx(ctx).Errorf("mcp trash_documents: EnqueuePayloadUpdate %s: %v", doc.ID, err)
			}
			trashed = append(trashed, documentTitle(doc))
		}
		workerwake.Notify()

		return textResult(fmt.Sprintf(
			"Moved %d document(s) to the trash: %s.\nThey can be restored with restore_documents, and list_trash shows what is in there.",
			len(trashed), strings.Join(trashed, "; "),
		)), nil, nil
	})
}

// ── restore_documents ───────────────────────────────────────────────────

type restoreDocumentsArgs struct {
	DocumentIDs []string `json:"document_ids" jsonschema:"the documents to bring back out of the trash (see list_trash)"`
}

func registerRestoreDocuments(server *mcp.Server) {
	mcp.AddTool(server, &mcp.Tool{
		Name:        "restore_documents",
		Description: "Bring documents back out of the trash and into the library, with their highlights, notes, tags and collection intact. Use list_trash to find their ids.",
	}, func(ctx context.Context, req *mcp.CallToolRequest, args restoreDocumentsArgs) (*mcp.CallToolResult, any, error) {
		user := userFromContext(ctx)
		if user == nil {
			return errResult("authentication required"), nil, nil
		}
		if len(args.DocumentIDs) == 0 {
			return errResult("document_ids is required"), nil, nil
		}

		docs := make([]*db.Document, 0, len(args.DocumentIDs))
		for _, id := range args.DocumentIDs {
			id = strings.TrimSpace(id)
			doc, err := db.GetDocument(id)
			if err != nil || doc.UserID != user.Email {
				return errResult(fmt.Sprintf("document %s not found in your library", id)), nil, nil
			}
			if doc.DeletedAt == nil {
				return errResult(fmt.Sprintf("document %s is not in the trash", id)), nil, nil
			}
			docs = append(docs, doc)
		}

		var restored, recreated []string
		for _, doc := range docs {
			path, remade, err := library.RestoreDocument(user.Email, doc)
			if remade {
				recreated = append(recreated, path)
			}
			if err != nil {
				logging.Ctx(ctx).Errorf("mcp restore_documents: RestoreDocument %s: %v", doc.ID, err)
				return errResult("failed to restore document " + doc.ID), nil, nil
			}
			// Clearing the flag puts the paper back into retrieval.
			if err := db.EnqueuePayloadUpdate(doc.ID, "deleted", ""); err != nil {
				logging.Ctx(ctx).Errorf("mcp restore_documents: EnqueuePayloadUpdate %s: %v", doc.ID, err)
			}
			restored = append(restored, documentTitle(doc))
		}
		workerwake.Notify()

		msg := fmt.Sprintf("Restored %d document(s): %s.", len(restored), strings.Join(restored, "; "))
		if len(recreated) > 0 {
			msg += fmt.Sprintf("\nTheir collection had been deleted while they were in the trash, so it was recreated: %s.", strings.Join(uniqueStrings(recreated), ", "))
		}
		return textResult(msg), nil, nil
	})
}

// ── list_trash ──────────────────────────────────────────────────────────

type listTrashArgs struct{}

func registerListTrash(server *mcp.Server) {
	mcp.AddTool(server, &mcp.Tool{
		Name: "list_trash",
		Description: "List the documents in your trash, most recently deleted first, with how long each has before it is purged for good. " +
			"Trashed papers are out of the library: they are not listed, searched, or cited until restore_documents brings them back.",
	}, func(ctx context.Context, req *mcp.CallToolRequest, _ listTrashArgs) (*mcp.CallToolResult, any, error) {
		user := userFromContext(ctx)
		if user == nil {
			return errResult("authentication required"), nil, nil
		}

		docs, err := db.ListTrashedDocuments(user.Email)
		if err != nil {
			logging.Ctx(ctx).Errorf("mcp list_trash: %v", err)
			return errResult("failed to list the trash"), nil, nil
		}
		if len(docs) == 0 {
			return textResult("Your trash is empty."), nil, nil
		}

		retention := db.TrashRetention()
		var b strings.Builder
		fmt.Fprintf(&b, "%d document(s) in the trash:\n\n", len(docs))
		for i, d := range docs {
			title := d.Description
			if title == "" {
				title = d.FileName
			}
			fmt.Fprintf(&b, "%d. %s\n", i+1, title)
			if d.Authors != "" {
				fmt.Fprintf(&b, "   authors: %s\n", d.Authors)
			}
			if d.Collection != "" {
				fmt.Fprintf(&b, "   was filed in: %s\n", d.Collection)
			}
			days := int(time.Until(d.DeletedAt.Add(retention)).Hours() / 24)
			if days < 0 {
				days = 0
			}
			fmt.Fprintf(&b, "   deleted: %s (purged for good in %d day(s))\n", d.DeletedAt.Format(time.DateOnly), days)
			fmt.Fprintf(&b, "   document_id: %s\n", d.ID)
		}
		return textResult(b.String()), nil, nil
	})
}

// documentTitle is what to call a paper when reporting back: its title, or the
// file name for one whose metadata was never filled in.
func documentTitle(doc *db.Document) string {
	if doc.Description != "" {
		return doc.Description
	}
	return doc.FileName
}

func uniqueStrings(in []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, s := range in {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}
