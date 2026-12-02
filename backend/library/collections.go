// Package library holds the operations that reshape a library: creating,
// renaming, moving and deleting collections, and filing papers into them.
//
// They live here rather than in the HTTP handlers because a collection is not
// one row. Its name is denormalized onto every document below it and into
// every Qdrant payload, its children take its place when it is deleted, and a
// paper carries both the collection's id and its path — so "rename" is half a
// dozen writes that have to agree. The web API and the MCP tools both reshape
// libraries, and an agent that renamed a collection through a second, simpler
// implementation would leave exactly the inconsistencies this package exists
// to prevent.
package library

import (
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"

	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/logging"
	"github.com/Jumpst3r/amberglow/backend/workerwake"
)

// MaxCollectionNameRunes bounds a collection's own name. Paths are built from
// these, so the cap is per level rather than over the whole path.
const MaxCollectionNameRunes = 100

// Errors callers map onto their own vocabulary — an HTTP status for the web
// API, a message for an agent.
var (
	// ErrNameTaken means a sibling already holds the requested name.
	ErrNameTaken = errors.New("a collection with that name already exists")
	// ErrNotFound means no collection of the caller's answers to the
	// reference they gave.
	ErrNotFound = errors.New("collection not found")
)

// NameError is a rejected collection name, carrying the reason to show. It is
// a distinct type so callers can answer 400 (or an agent-readable message)
// without matching on the text.
type NameError struct{ Reason string }

func (e *NameError) Error() string { return e.Reason }

// ValidateName rejects the names a collection may not take.
//
// The separator is reserved because documents.collection stores a
// collection's path, so a name containing one would be read back as two
// levels of a tree that does not exist.
func ValidateName(name string) error {
	switch {
	case name == "":
		return &NameError{"collection name is required"}
	case len([]rune(name)) > MaxCollectionNameRunes:
		return &NameError{"collection name is too long"}
	// Names beginning with "__" are reserved for sentinels (e.g. __default,
	// __all, __readlater) used across the filter UI and BibTeX export routes.
	case strings.HasPrefix(name, "__"):
		return &NameError{"collection name is reserved"}
	case strings.Contains(name, db.CollectionPathSeparator):
		return &NameError{"collection names cannot contain " + db.CollectionPathSeparator + "; nest the collection instead"}
	}
	return nil
}

// ValidatePath runs ValidateName over every level of a path, so a request to
// create "Thesis/__all" is refused at the level that is actually wrong.
func ValidatePath(path string) error {
	segments := db.SplitCollectionPath(path)
	if len(segments) == 0 {
		return &NameError{"collection path is required"}
	}
	if len(segments) > db.MaxCollectionDepth {
		return &NameError{db.ErrCollectionTooDeep.Error()}
	}
	for _, segment := range segments {
		if err := ValidateName(segment); err != nil {
			return err
		}
	}
	return nil
}

// Resolve turns a reference — a collection id or a collection path — into the
// collection it names, or nil when the caller owns no such collection.
//
// Both forms have to work. A nested collection's path contains a separator,
// which a URL segment cannot carry, so the web client addresses it by id;
// an agent, which reads paths out of list_collections, names it by path.
func Resolve(ownerID, ref string) (*db.Collection, error) {
	ref = strings.TrimSpace(ref)
	if ref == "" || strings.HasPrefix(ref, "__") {
		return nil, nil
	}
	if _, err := uuid.Parse(ref); err == nil {
		col, err := db.GetCollectionByID(ref)
		if err != nil {
			return nil, err
		}
		if col == nil || col.OwnerID != ownerID {
			return nil, nil
		}
		return col, nil
	}
	return db.ResolveCollectionPath(ownerID, ref)
}

// PathOf turns that same reference into the path documents carry in their
// denormalized collection column. An id resolves to its path; anything else
// is already one.
func PathOf(ownerID, ref string) string {
	if col, err := Resolve(ownerID, ref); err == nil && col != nil {
		if path, err := db.CollectionPath(col.ID); err == nil && path != "" {
			return path
		}
	}
	return strings.TrimSpace(ref)
}

// looksLikeID reports whether a reference is a collection id rather than a
// path. An id that resolves to nothing is a mistake worth reporting: unlike a
// name, it cannot be a collection that only exists as text on documents.
func looksLikeID(ref string) bool {
	_, err := uuid.Parse(strings.TrimSpace(ref))
	return err == nil
}

// LastPathSegment returns a collection path's own name, without its ancestors.
func LastPathSegment(path string) string {
	segments := db.SplitCollectionPath(path)
	if len(segments) == 0 {
		return path
	}
	return segments[len(segments)-1]
}

// SyncPaths rewrites documents.collection across a collection's subtree after
// a rename or a move, and pushes the same change to the Qdrant payloads
// through the async queue. Returns how many documents changed.
//
// oldPath is where the collection used to sit, or "" when the caller does not
// know: papers that carry the path as text but never got a collection_id are
// outside the tree walk, and are moved by matching that old text instead. They
// would otherwise be left behind as a phantom collection holding papers that
// have already moved.
//
// The collection *id* on each point is untouched on purpose: it is what
// retrieval filters on, and it is precisely the thing a rename or a move does
// not change.
func SyncPaths(ownerID, rootID, oldPath string) int {
	changed, err := db.SyncSubtreeDocumentPaths(rootID)
	if err != nil {
		logging.Errorf("library: SyncSubtreeDocumentPaths %s: %v", rootID, err)
	}
	if oldPath != "" {
		newPath, perr := db.CollectionPath(rootID)
		if perr != nil {
			logging.Errorf("library: CollectionPath %s: %v", rootID, perr)
		} else if newPath != "" {
			orphans, oerr := db.RelabelCollectionTextPaths(ownerID, oldPath, newPath)
			if oerr != nil {
				logging.Errorf("library: RelabelCollectionTextPaths %s: %v", oldPath, oerr)
			}
			changed = append(changed, orphans...)
		}
	}
	for _, row := range changed {
		if err := db.EnqueuePayloadUpdate(row.DocID, "collection", row.Path); err != nil {
			logging.Errorf("library: EnqueuePayloadUpdate %s: %v", row.DocID, err)
		}
	}
	if len(changed) > 0 {
		workerwake.Notify()
	}
	return len(changed)
}

// Create adds one collection under parentID (nil for the top level) and
// returns it with its full path. Creation is idempotent: a collection that is
// already there is returned as it stands.
func Create(ownerID, name string, parentID *string) (*db.Collection, string, error) {
	name = strings.TrimSpace(name)
	if err := ValidateName(name); err != nil {
		return nil, "", err
	}
	if parentID != nil {
		parent, err := db.GetCollectionByID(*parentID)
		if err != nil {
			return nil, "", err
		}
		if parent == nil || parent.OwnerID != ownerID {
			return nil, "", ErrNotFound
		}
	}
	col, err := db.CreateCollectionUnder(ownerID, name, parentID)
	if err != nil {
		return nil, "", err
	}
	path, err := db.CollectionPath(col.ID)
	if err != nil {
		logging.Errorf("library: CollectionPath %s: %v", col.ID, err)
		path = col.Name
	}
	return col, path, nil
}

// CreatePath creates a whole path at once, making every level that does not
// exist yet — "Thesis/Related Work/Seminal" from nothing in one call. It is
// how an agent builds a sub-collection without first having to look up the
// parent's id.
func CreatePath(ownerID, path string) (*db.Collection, string, error) {
	path = strings.TrimSpace(path)
	if err := ValidatePath(path); err != nil {
		return nil, "", err
	}
	// An existing collection whose own name contains a separator wins over
	// reading the string as a path, the same way filing a paper does, so a
	// legacy name keeps resolving to itself.
	if existing, err := db.ResolveCollectionPath(ownerID, path); err == nil && existing != nil {
		full, perr := db.CollectionPath(existing.ID)
		if perr != nil || full == "" {
			full = path
		}
		return existing, full, nil
	}

	var parentID *string
	var col *db.Collection
	for _, segment := range db.SplitCollectionPath(path) {
		created, _, err := Create(ownerID, segment, parentID)
		if err != nil {
			return nil, "", err
		}
		col = created
		id := created.ID
		parentID = &id
	}
	full, err := db.CollectionPath(col.ID)
	if err != nil || full == "" {
		full = path
	}
	return col, full, nil
}

// Result is what a reshaping operation changed: where the collection now
// sits, and how many documents had their denormalized path rewritten.
type Result struct {
	// Path is the collection's full path after the operation.
	Path string
	// Updated counts the documents whose stored path changed with it.
	Updated int
}

// Rename changes a collection's own name, leaving it exactly where it sits.
//
// A collection that only ever existed as text on documents has no row to
// rename; those documents are rewritten directly, so a library assembled
// before the collections table can still be reorganized.
func Rename(ownerID, ref, newName string) (Result, error) {
	newName = strings.TrimSpace(newName)
	if err := ValidateName(newName); err != nil {
		return Result{}, err
	}

	oldPath := PathOf(ownerID, ref)
	if oldPath == "" {
		return Result{}, ErrNotFound
	}
	col, err := Resolve(ownerID, ref)
	if err != nil {
		return Result{}, err
	}
	if col == nil && looksLikeID(ref) {
		return Result{}, ErrNotFound
	}

	// Which name is "its own" comes from the row where there is one, never
	// from splitting the path: a collection created before nesting may itself
	// be called "OS/Kernel", and splitting that would rename a collection
	// called "Kernel" inside an "OS" that does not exist.
	ownName, parentPath := oldPath, ""
	if col != nil {
		ownName = col.Name
		if col.ParentID != nil {
			if p, perr := db.CollectionPath(*col.ParentID); perr == nil {
				parentPath = p
			}
		}
	} else {
		parentPath = db.ParentCollectionPath(oldPath)
		ownName = LastPathSegment(oldPath)
	}

	if newName == ownName {
		return Result{Path: oldPath}, nil
	}
	newPath := newName
	if parentPath != "" {
		newPath = parentPath + db.CollectionPathSeparator + newName
	}

	// Reject collisions with a sibling so the rename can't silently merge two
	// collections together. Two collections under different parents may share
	// a name, so the check is against the destination path, not the name.
	if existing, err := db.ResolveCollectionPath(ownerID, newPath); err == nil && existing != nil {
		return Result{}, ErrNameTaken
	}

	if col != nil {
		if err := db.RenameCollection(col.ID, ownerID, newName); err != nil {
			if errors.Is(err, db.ErrCollectionNameTaken) {
				return Result{}, ErrNameTaken
			}
			return Result{}, err
		}
		// One rewrite covers the collection's own documents and every
		// document nested below it, whose paths all start with the name that
		// just changed — including the ones that carry the path only as text.
		return Result{Path: newPath, Updated: SyncPaths(ownerID, col.ID, oldPath)}, nil
	}

	// No row: a collection that only ever existed as text on documents.
	docs, err := db.ListDocumentsByUserID(ownerID)
	if err != nil {
		return Result{}, err
	}
	updated := 0
	for _, doc := range docs {
		if doc.Collection != oldPath {
			continue
		}
		if err := db.UpdateDocumentFields(doc.ID, map[string]string{"collection": newPath}); err != nil {
			logging.Errorf("library: rename UpdateDocumentFields %s: %v", doc.ID, err)
			continue
		}
		// Defer the Qdrant payload write to the ingestion worker so the
		// rename returns immediately.
		if err := db.EnqueuePayloadUpdate(doc.ID, "collection", newPath); err != nil {
			logging.Errorf("library: rename EnqueuePayloadUpdate %s: %v", doc.ID, err)
		}
		updated++
	}
	if updated == 0 {
		// No row, and no document carries the name either: there is nothing
		// here to rename, and reporting success would have the caller believe
		// a collection it never had has been renamed.
		return Result{}, ErrNotFound
	}
	workerwake.Notify()
	return Result{Path: newPath, Updated: updated}, nil
}

// Move re-parents a collection. A nil parentID moves it back to the top
// level.
//
// Only a collection with a row can move: nesting is a property of the tree,
// and a name that exists only as text on documents is not in it. Cycles and
// over-deep moves come back as db.ErrCollectionCycle and
// db.ErrCollectionTooDeep so the caller can say what went wrong.
func Move(ownerID, ref string, parentID *string) (Result, error) {
	col, err := Resolve(ownerID, ref)
	if err != nil {
		return Result{}, err
	}
	if col == nil {
		return Result{}, ErrNotFound
	}

	// Where it sat before, so the documents that carry the path as text can
	// be moved with it.
	oldPath, err := db.CollectionPath(col.ID)
	if err != nil {
		logging.Errorf("library: CollectionPath %s: %v", col.ID, err)
	}

	if err := db.MoveCollection(col.ID, ownerID, parentID); err != nil {
		if errors.Is(err, db.ErrCollectionNotFound) {
			return Result{}, ErrNotFound
		}
		if errors.Is(err, db.ErrCollectionNameTaken) {
			return Result{}, ErrNameTaken
		}
		return Result{}, err
	}

	// The move changed the path of every collection below it, and documents
	// carry that path for display and filtering.
	updated := SyncPaths(ownerID, col.ID, oldPath)

	path, perr := db.CollectionPath(col.ID)
	if perr != nil {
		logging.Errorf("library: CollectionPath %s: %v", col.ID, perr)
	}
	return Result{Path: path, Updated: updated}, nil
}

// DocumentPolicy says what becomes of the papers filed directly in a
// collection that is being deleted.
type DocumentPolicy int

const (
	// TrashDocuments sends them to the trash, where their owner has the
	// retention window to change their mind. This is what the library's own
	// delete does.
	TrashDocuments DocumentPolicy = iota
	// LiftDocuments keeps them, moving them up into the deleted collection's
	// parent — or out of every collection when it was top-level. The papers
	// go exactly where the sub-collections go, so deleting a collection means
	// "remove this level", not "remove what is inside it".
	LiftDocuments
)

// DeleteResult reports what a delete did to the papers that were inside.
type DeleteResult struct {
	// Trashed counts documents sent to the trash.
	Trashed int
	// Moved counts documents lifted into the parent instead.
	Moved int
	// MovedTo is where they were lifted to, empty when that is "no
	// collection" or when nothing moved.
	MovedTo string
	// Promoted names the sub-collections that took the deleted collection's
	// place, by the path they now have.
	Promoted []string
	// Failed counts the papers the delete could not act on. A caller that
	// changed nothing at all, with failures to show for it, should report the
	// failure rather than an empty success.
	Failed int
}

// Delete removes a collection, keeping the collections nested inside it: they
// move up to take its place, so the papers filed inside them stay where they
// are. What happens to the papers filed directly in it is the caller's
// choice — see DocumentPolicy.
func Delete(ownerID, ref string, policy DocumentPolicy) (DeleteResult, error) {
	var result DeleteResult

	path := PathOf(ownerID, ref)
	if path == "" {
		return result, ErrNotFound
	}
	col, err := Resolve(ownerID, ref)
	if err != nil {
		return result, err
	}
	if col == nil && looksLikeID(ref) {
		return result, ErrNotFound
	}

	// Where a lifted paper lands: the parent of the collection being
	// deleted, which is where its sub-collections are going too.
	parentID, parentPath := "", ""
	if policy == LiftDocuments {
		switch {
		case col != nil && col.ParentID != nil:
			parentID = *col.ParentID
			if p, perr := db.CollectionPath(parentID); perr == nil {
				parentPath = p
			}
		case col == nil:
			// A text-only collection has no parent row; its path still says
			// where it sits.
			parentPath = db.ParentCollectionPath(path)
			if parent, perr := db.ResolveCollectionPath(ownerID, parentPath); perr == nil && parent != nil {
				parentID = parent.ID
			}
		}
	}

	docs, err := db.ListDocumentsByUserID(ownerID)
	if err != nil {
		return result, err
	}
	if col == nil && !collectionHoldsAny(docs, path) {
		// Neither a row nor a paper filed under the name: nothing to delete.
		return result, ErrNotFound
	}
	notify := false
	for _, doc := range docs {
		if doc.Collection != path {
			continue
		}
		if policy == LiftDocuments {
			if err := db.UpdateDocumentFields(doc.ID, map[string]string{"collection": parentPath}); err != nil {
				logging.Errorf("library: delete UpdateDocumentFields %s: %v", doc.ID, err)
				result.Failed++
				continue
			}
			// Unconditionally, empty id included: a paper that keeps the id
			// of the collection it just left goes on counting towards it.
			if err := db.SyncDocumentCollectionID(doc.ID, parentID); err != nil {
				logging.Errorf("library: delete SyncDocumentCollectionID %s: %v", doc.ID, err)
			}
			if err := db.EnqueueCollectionPayloadUpdate(doc.ID, parentPath, parentID); err != nil {
				logging.Errorf("library: delete EnqueueCollectionPayloadUpdate %s: %v", doc.ID, err)
			} else {
				notify = true
			}
			result.Moved++
			continue
		}
		if err := db.SoftDeleteDocument(doc.ID, ownerID); err != nil {
			logging.Errorf("library: delete SoftDeleteDocument %s: %v", doc.ID, err)
			result.Failed++
			continue
		}
		// To the trash, not to the cleanup queue: deleting a collection is
		// the single gesture most likely to take annotated papers with it.
		if err := db.EnqueuePayloadUpdate(doc.ID, "deleted", "true"); err != nil {
			logging.Errorf("library: delete EnqueuePayloadUpdate %s: %v", doc.ID, err)
		} else {
			notify = true
		}
		result.Trashed++
	}
	// Papers already in the trash follow the same move, whichever policy
	// applies to the live ones: a trashed paper keeps its collection so it
	// can be restored into it, and that collection is about to go. They are
	// not counted — the caller is reporting on the library, not the trash.
	if trashed, terr := db.ListTrashedDocumentIDsInCollection(ownerID, path); terr != nil {
		logging.Errorf("library: delete ListTrashedDocumentIDsInCollection %q: %v", path, terr)
	} else {
		toPath := parentPathForTrash(policy, parentPath, ownerID, col)
		toID := parentIDForTrash(policy, parentID, col)
		for _, id := range trashed {
			if err := db.RefileTrashedDocument(id, toPath, toID); err != nil {
				logging.Errorf("library: delete RefileTrashedDocument %s: %v", id, err)
			}
		}
	}
	if notify {
		workerwake.Notify()
	}
	if result.Moved > 0 {
		result.MovedTo = parentPath
	}

	// Drop the formal collection row too. Without this an emptied collection
	// (including ones created empty) would linger and reappear as a 0-count
	// tab.
	//
	// Its children are not deleted with it: db.DeleteCollection lifts them up
	// to take its place. Their paths do change — one level just disappeared
	// from above them — so each promoted subtree is rewritten afterwards.
	if col != nil {
		children, cerr := db.ListChildCollections(col.ID)
		if cerr != nil {
			logging.Errorf("library: ListChildCollections %s: %v", col.ID, cerr)
		}
		// Their paths before the promotion, so the text-only documents under
		// each child move with it.
		childPaths := make(map[string]string, len(children))
		for _, child := range children {
			if p, perr := db.CollectionPath(child.ID); perr == nil {
				childPaths[child.ID] = p
			}
		}
		if err := db.DeleteCollection(col.ID, ownerID); err != nil {
			return result, err
		}
		for _, child := range children {
			SyncPaths(ownerID, child.ID, childPaths[child.ID])
			if p, perr := db.CollectionPath(child.ID); perr == nil && p != "" {
				result.Promoted = append(result.Promoted, p)
			}
		}
	}

	return result, nil
}

// parentPathForTrash is where a paper already in the trash is re-filed when
// its collection is deleted. Under LiftDocuments that is where the live papers
// went; under TrashDocuments the parent was never resolved, so it is worked
// out here — the trashed papers go up a level either way, never into a ghost.
func parentPathForTrash(policy DocumentPolicy, liftedTo, ownerID string, col *db.Collection) string {
	if policy == LiftDocuments {
		return liftedTo
	}
	if col != nil && col.ParentID != nil {
		if p, err := db.CollectionPath(*col.ParentID); err == nil {
			return p
		}
	}
	return ""
}

func parentIDForTrash(policy DocumentPolicy, liftedTo string, col *db.Collection) string {
	if policy == LiftDocuments {
		return liftedTo
	}
	if col != nil && col.ParentID != nil {
		return *col.ParentID
	}
	return ""
}

// RestoreDocument brings one trashed paper back into the library and makes
// sure the collection it remembers still exists. A collection deleted while
// the paper was in the trash would otherwise come back as a name with no
// collection behind it — listed, filterable, but impossible to rename, move,
// share or delete — so the paper is re-filed through the same path the move
// dialog uses, which recreates the collection. It reports the collection the
// paper is in afterwards and whether that collection had to be recreated.
func RestoreDocument(ownerID string, doc *db.Document) (path string, recreated bool, err error) {
	if err := db.RestoreDocument(doc.ID); err != nil {
		return "", false, err
	}
	if doc.Collection == "" {
		return "", false, nil
	}
	existing, rerr := db.ResolveCollectionPath(ownerID, doc.Collection)
	if rerr == nil && existing != nil {
		if doc.CollectionID == nil || *doc.CollectionID != existing.ID {
			if err := db.SyncDocumentCollectionID(doc.ID, existing.ID); err != nil {
				logging.Errorf("library: restore SyncDocumentCollectionID %s: %v", doc.ID, err)
			}
		}
		return doc.Collection, false, nil
	}
	res, ferr := FileDocuments(ownerID, []string{doc.ID}, doc.Collection)
	if ferr != nil {
		logging.Errorf("library: restore re-filing %s into %q: %v", doc.ID, doc.Collection, ferr)
		return doc.Collection, false, nil
	}
	return res.Path, true, nil
}

// collectionHoldsAny reports whether any of these documents is filed directly
// under path.
func collectionHoldsAny(docs []db.Document, path string) bool {
	for _, doc := range docs {
		if doc.Collection == path {
			return true
		}
	}
	return false
}

// FileResult is what filing a batch of papers moved, and where to.
type FileResult struct {
	// Filed counts the documents whose collection changed.
	Filed int
	// Path is the collection they landed in, which is not always the one that
	// was asked for: a path that resolves to an existing collection whose own
	// name contains a separator lands on that collection instead. Empty means
	// they were filed out of every collection.
	Path string
	// CollectionID is that collection's id, empty for the uncategorized case.
	CollectionID string
}

// FileDocuments moves documents into a collection, creating every missing
// level of the path. An empty target files them out of every collection.
//
// A document belongs to exactly one collection, so this is a move: it takes
// each paper out of wherever it was.
func FileDocuments(ownerID string, docIDs []string, collection string) (FileResult, error) {
	result := FileResult{}

	// The same resolution the web move dialog goes through: every missing
	// level of the path is created, and the row then carries the path the
	// collection actually has rather than the string that was asked for.
	collectionID, path, err := db.ResolveCollectionTarget(ownerID, collection)
	if err != nil {
		return result, err
	}
	result.Path, result.CollectionID = path, collectionID

	for _, id := range docIDs {
		if err := db.UpdateDocumentFields(id, map[string]string{"collection": path}); err != nil {
			return result, fmt.Errorf("filing document %s: %w", id, err)
		}
		if err := db.EnqueueCollectionPayloadUpdate(id, path, collectionID); err != nil {
			logging.Errorf("library: file EnqueueCollectionPayloadUpdate %s: %v", id, err)
		}
		// Unconditionally, empty id included: filing a paper out of every
		// collection has to clear the column, or it stays in the old one for
		// every id-based read — its counts, its listing, and the access its
		// collaborators have to it.
		if err := db.SyncDocumentCollectionID(id, collectionID); err != nil {
			logging.Errorf("library: file SyncDocumentCollectionID %s: %v", id, err)
		}
		result.Filed++
	}
	if result.Filed > 0 {
		workerwake.Notify()
		// A paper filed on purpose has no automatic decision left to undo.
		if err := db.MarkAutofileOverridden(docIDs); err != nil {
			logging.Errorf("library: file MarkAutofileOverridden: %v", err)
		}
	}
	return result, nil
}
