package db

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/lib/pq"
)

// MaxCollectionDepth bounds how deeply collections may nest, counting the root
// as depth 1. The recursive queries behind every subtree scope are cheap but
// not free, and a tree deeper than this stops being navigable in the library
// long before it stops being queryable.
const MaxCollectionDepth = 8

// CollectionPathSeparator joins the names on the way down to a nested
// collection ("Thesis/Related Work"). A name is only unique among its
// siblings, so the path is what the name-addressed surfaces — the library
// filter, documents.collection, the MCP tools — use to identify one collection
// unambiguously.
const CollectionPathSeparator = "/"

// Errors returned by the tree-shaping operations, so handlers can answer 400
// with a specific reason instead of a generic failure.
var (
	// ErrCollectionCycle means the requested parent is the collection itself
	// or one of its own descendants.
	ErrCollectionCycle = errors.New("a collection cannot be moved inside itself")
	// ErrCollectionTooDeep means the move would push some collection in the
	// moved subtree past MaxCollectionDepth.
	ErrCollectionTooDeep = errors.New("collections cannot nest more than " + maxDepthText + " levels deep")
	// ErrCollectionNameTaken means the destination already holds a sibling
	// with this name.
	ErrCollectionNameTaken = errors.New("a collection with that name already exists here")
	// ErrCollectionNotFound means the collection does not exist, or is not the
	// caller's to reshape.
	ErrCollectionNotFound = errors.New("collection not found")
)

const maxDepthText = "8"

// Collection is one collection in its owner's library.
type Collection struct {
	ID      string `json:"id"`
	OwnerID string `json:"owner_id"`
	Name    string `json:"name"`
	// ParentID is the collection this one sits in, nil at the root level.
	// Parent and child always share an owner: nesting organizes one person's
	// library, it does not move a collection between libraries.
	ParentID   *string    `json:"parent_id"`
	FolderID   *string    `json:"folder_id,omitempty"`
	SortOrder  int        `json:"sort_order"`
	ArchivedAt *time.Time `json:"archived_at,omitempty"`
	CreatedAt  time.Time  `json:"created_at"`
	UpdatedAt  time.Time  `json:"updated_at"`
}

// SharedCollection is a collection that has been shared with the requesting user.
type SharedCollection struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	ParentID    string `json:"parent_id,omitempty"`
	OwnerID     string `json:"owner_id"`
	OwnerName   string `json:"owner_name"`
	OwnerAvatar string `json:"owner_avatar"`
	Permission  string `json:"permission"`
	// DocumentCount spans the shared collection's whole subtree, because that
	// is exactly what the share grants access to.
	DocumentCount int `json:"document_count"`
	// Children are included so a shared parent can be rendered as the same tree
	// the owner shared, without making each descendant look like a separate
	// share. They are metadata only; access is still granted by the membership
	// on the root collection.
	Children []SharedCollection `json:"children,omitempty"`
}

// SharedCollectionEntry is one addressable collection in a shared tree. Path
// is computed while walking the tree because collection names are only unique
// among siblings; consumers outside a tree need the full path to distinguish
// two descendants with the same name.
type SharedCollectionEntry struct {
	Collection *SharedCollection
	Path       string
	Depth      int
}

// FlattenSharedCollections returns every shared root and descendant in
// parent-first order. A membership remains attached only to its root, but each
// descendant is independently readable (and may be writable) through that
// membership, so callers such as MCP must expose each descendant's ID.
func FlattenSharedCollections(roots []SharedCollection) []SharedCollectionEntry {
	var out []SharedCollectionEntry
	var visit func(*SharedCollection, string, int)
	visit = func(collection *SharedCollection, parentPath string, depth int) {
		path := collection.Name
		if parentPath != "" {
			path = parentPath + CollectionPathSeparator + collection.Name
		}
		out = append(out, SharedCollectionEntry{Collection: collection, Path: path, Depth: depth})
		for i := range collection.Children {
			visit(&collection.Children[i], path, depth+1)
		}
	}
	for i := range roots {
		visit(&roots[i], "", 0)
	}
	return out
}

// CollectionPreview is the public, non-document part of a collection tree.
// DocumentCount is the number of papers filed directly in this collection;
// the share's total count remains on the root SharedCollection/document_count.
type CollectionPreview struct {
	Name          string              `json:"name"`
	DocumentCount int                 `json:"document_count"`
	Children      []CollectionPreview `json:"children,omitempty"`
}

// collectionColumns is the column list every Collection scan reads, in the
// order scanCollection expects.
const collectionColumns = `id, owner_id, name, parent_id, folder_id, sort_order, archived_at, created_at, updated_at`

func scanCollection(row interface{ Scan(...any) error }) (*Collection, error) {
	var c Collection
	var parent sql.NullString
	var folder sql.NullString
	var archived sql.NullTime
	if err := row.Scan(&c.ID, &c.OwnerID, &c.Name, &parent, &folder, &c.SortOrder, &archived, &c.CreatedAt, &c.UpdatedAt); err != nil {
		return nil, err
	}
	if parent.Valid {
		p := parent.String
		c.ParentID = &p
	}
	if folder.Valid {
		f := folder.String
		c.FolderID = &f
	}
	if archived.Valid {
		c.ArchivedAt = &archived.Time
	}
	return &c, nil
}

// CreateCollection inserts a new top-level collection. Returns the existing one
// on conflict.
func CreateCollection(ownerID, name string) (*Collection, error) {
	return CreateCollectionUnder(ownerID, name, nil)
}

// CreateCollectionUnder inserts a collection under parentID (nil for the root
// level). Returns the existing collection when one already sits there under the
// same name, so creation is idempotent.
func CreateCollectionUnder(ownerID, name string, parentID *string) (*Collection, error) {
	if parentID != nil {
		parent, err := GetCollectionByID(*parentID)
		if err != nil {
			return nil, err
		}
		if parent == nil || parent.OwnerID != ownerID {
			return nil, ErrCollectionNotFound
		}
		depth, err := CollectionDepth(parent.ID)
		if err != nil {
			return nil, err
		}
		if depth >= MaxCollectionDepth {
			return nil, ErrCollectionTooDeep
		}
	}
	// COALESCE on the conflict target matches the partial-free unique index
	// created in migration 000057, which folds the root level onto a sentinel
	// UUID so NULL parents still collide with each other.
	var sortOrder int
	if err := DB.QueryRow(`
		SELECT COALESCE(MAX(sort_order), -1) + 1
		FROM collections
		WHERE owner_id = $1 AND parent_id IS NOT DISTINCT FROM $2
	`, ownerID, parentID).Scan(&sortOrder); err != nil {
		return nil, err
	}
	row := DB.QueryRow(`
		INSERT INTO collections (owner_id, name, parent_id, sort_order)
		VALUES ($1, $2, $3, $4)
		ON CONFLICT (owner_id, COALESCE(parent_id, '00000000-0000-0000-0000-000000000000'::uuid), name)
		DO UPDATE SET updated_at = NOW()
		RETURNING `+collectionColumns, ownerID, name, parentID, sortOrder)
	return scanCollection(row)
}

// GetCollectionByID fetches a collection by its UUID.
func GetCollectionByID(id string) (*Collection, error) {
	c, err := scanCollection(DB.QueryRow(`SELECT `+collectionColumns+` FROM collections WHERE id = $1`, id))
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return c, nil
}

// ResolveCollectionPath resolves a collection from its path ("Thesis/Related
// Work"), returning nil when no such collection exists.
//
// An exact name match at the root is tried first, so a root collection whose
// name contains a slash (possible in data written before collections nested)
// resolves to itself rather than being read as a path into a tree that does
// not exist.
func ResolveCollectionPath(ownerID, path string) (*Collection, error) {
	if path == "" {
		return nil, nil
	}
	c, err := scanCollection(DB.QueryRow(
		`SELECT `+collectionColumns+` FROM collections WHERE owner_id = $1 AND parent_id IS NULL AND name = $2`,
		ownerID, path))
	if err == nil {
		return c, nil
	}
	if err != sql.ErrNoRows {
		return nil, err
	}
	if !strings.Contains(path, CollectionPathSeparator) {
		return nil, nil
	}

	var (
		parentID *string
		found    *Collection
	)
	for _, segment := range SplitCollectionPath(path) {
		var row *sql.Row
		if parentID == nil {
			row = DB.QueryRow(`SELECT `+collectionColumns+`
				FROM collections WHERE owner_id = $1 AND parent_id IS NULL AND name = $2`, ownerID, segment)
		} else {
			row = DB.QueryRow(`SELECT `+collectionColumns+`
				FROM collections WHERE owner_id = $1 AND parent_id = $2 AND name = $3`, ownerID, *parentID, segment)
		}
		c, err := scanCollection(row)
		if err == sql.ErrNoRows {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		parentID = &c.ID
		found = c
	}
	return found, nil
}

// SplitCollectionPath breaks a path into its segments, dropping empty ones so
// a stray or doubled separator does not create an unnamed level.
func SplitCollectionPath(path string) []string {
	var out []string
	for _, segment := range strings.Split(path, CollectionPathSeparator) {
		if segment = strings.TrimSpace(segment); segment != "" {
			out = append(out, segment)
		}
	}
	return out
}

// CollectionPath returns the full path of a collection, ancestors first.
func CollectionPath(id string) (string, error) {
	rows, err := DB.Query(`
		WITH RECURSIVE up AS (
			SELECT c.id, c.name, c.parent_id, 1 AS depth FROM collections c WHERE c.id = $1
			UNION ALL
			SELECT c.id, c.name, c.parent_id, up.depth + 1
			FROM collections c JOIN up ON c.id = up.parent_id
			WHERE up.depth < $2
		)
		SELECT name FROM up ORDER BY depth DESC
	`, id, MaxCollectionDepth)
	if err != nil {
		return "", err
	}
	defer rows.Close()
	var names []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return "", err
		}
		names = append(names, name)
	}
	if err := rows.Err(); err != nil {
		return "", err
	}
	return strings.Join(names, CollectionPathSeparator), nil
}

// CollectionPathsByID returns the full path of each of the given collections,
// keyed by id, in one round trip. It walks the same ancestor chain, to the same
// depth bound, as CollectionPath; an id with no row is absent from the map.
//
// Callers resolving many collections at once (a library list, a document's
// memberships) use it instead of CollectionPath in a loop, which would cost one
// recursive query per collection.
func CollectionPathsByID(ids []string) (map[string]string, error) {
	out := make(map[string]string, len(ids))
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := DB.Query(`
		WITH RECURSIVE up AS (
			SELECT c.id AS seed, c.name, c.parent_id, 1 AS depth
			FROM collections c WHERE c.id = ANY($1::uuid[])
			UNION ALL
			SELECT up.seed, c.name, c.parent_id, up.depth + 1
			FROM collections c JOIN up ON c.id = up.parent_id
			WHERE up.depth < $2
		)
		SELECT seed::text, string_agg(name, $3 ORDER BY depth DESC)
		FROM up GROUP BY seed
	`, pq.Array(ids), MaxCollectionDepth, CollectionPathSeparator)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id, path string
		if err := rows.Scan(&id, &path); err != nil {
			return nil, err
		}
		out[id] = path
	}
	return out, rows.Err()
}

// ListCollectionsByOwnerID returns all collections owned by the user, at every
// level of the tree.
func ListCollectionsByOwnerID(ownerID string) ([]Collection, error) {
	rows, err := DB.Query(`SELECT `+collectionColumns+`
		FROM collections WHERE owner_id = $1
		ORDER BY parent_id NULLS FIRST, sort_order ASC, name ASC`, ownerID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Collection
	for rows.Next() {
		c, err := scanCollection(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *c)
	}
	return out, rows.Err()
}

// CollectionSubtreeIDs returns rootID followed by every collection nested
// underneath it. This is the one subtree walk every collection-scoped read goes
// through — listing, counting, retrieval, bibliography — so that "a collection"
// means the same set of documents everywhere.
func CollectionSubtreeIDs(rootID string) ([]string, error) {
	rows, err := DB.Query(`
		WITH RECURSIVE subtree AS (
			SELECT id, 1 AS depth FROM collections WHERE id = $1
			UNION ALL
			SELECT c.id, s.depth + 1 FROM collections c
			JOIN subtree s ON c.parent_id = s.id
			WHERE s.depth < $2
		)
		SELECT id FROM subtree
	`, rootID, MaxCollectionDepth)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// CollectionAncestorIDs returns the collections above id, nearest parent first.
// Sharing resolves against these as well as the collection itself, which is
// what makes a share on a parent reach its whole subtree.
func CollectionAncestorIDs(id string) ([]string, error) {
	rows, err := DB.Query(`
		WITH RECURSIVE up AS (
			SELECT c.id, c.parent_id, 1 AS depth FROM collections c WHERE c.id = $1
			UNION ALL
			SELECT c.id, c.parent_id, up.depth + 1
			FROM collections c JOIN up ON c.id = up.parent_id
			WHERE up.depth < $2
		)
		SELECT id FROM up WHERE id <> $1 ORDER BY depth ASC
	`, id, MaxCollectionDepth)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var ancestorID string
		if err := rows.Scan(&ancestorID); err != nil {
			return nil, err
		}
		out = append(out, ancestorID)
	}
	return out, rows.Err()
}

// CollectionDepth returns how far down the tree a collection sits, counting
// itself: 1 for a root collection, 2 for its children.
func CollectionDepth(id string) (int, error) {
	var depth int
	err := DB.QueryRow(`
		WITH RECURSIVE up AS (
			SELECT c.id, c.parent_id, 1 AS depth FROM collections c WHERE c.id = $1
			UNION ALL
			SELECT c.id, c.parent_id, up.depth + 1
			FROM collections c JOIN up ON c.id = up.parent_id
			WHERE up.depth < $2
		)
		SELECT COALESCE(MAX(depth), 0) FROM up
	`, id, MaxCollectionDepth).Scan(&depth)
	return depth, err
}

// CollectionSubtreeHeight returns how many levels the subtree rooted at id
// spans, counting the root: 1 for a leaf. A move has to fit the whole subtree
// under the new parent, not just the collection being moved.
func CollectionSubtreeHeight(rootID string) (int, error) {
	var height int
	err := DB.QueryRow(`
		WITH RECURSIVE subtree AS (
			SELECT id, 1 AS depth FROM collections WHERE id = $1
			UNION ALL
			SELECT c.id, s.depth + 1 FROM collections c
			JOIN subtree s ON c.parent_id = s.id
			WHERE s.depth < $2
		)
		SELECT COALESCE(MAX(depth), 0) FROM subtree
	`, rootID, MaxCollectionDepth).Scan(&height)
	return height, err
}

// MoveCollection re-parents a collection the caller owns. Pass a nil parentID
// to move it back to the root level.
//
// Both failure modes callers care about are checked here rather than left to
// the database: a move into the collection's own subtree would orphan the rows
// into a cycle no query could escape, and a move that pushes the subtree past
// MaxCollectionDepth would make every recursive scope truncate silently.
func MoveCollection(id, ownerID string, parentID *string) error {
	col, err := GetCollectionByID(id)
	if err != nil {
		return err
	}
	if col == nil || col.OwnerID != ownerID {
		return ErrCollectionNotFound
	}

	height, err := CollectionSubtreeHeight(id)
	if err != nil {
		return err
	}

	if parentID == nil {
		if height > MaxCollectionDepth {
			return ErrCollectionTooDeep
		}
		return execMove(id, ownerID, nil)
	}

	if *parentID == id {
		return ErrCollectionCycle
	}
	parent, err := GetCollectionByID(*parentID)
	if err != nil {
		return err
	}
	if parent == nil || parent.OwnerID != ownerID {
		return ErrCollectionNotFound
	}
	subtree, err := CollectionSubtreeIDs(id)
	if err != nil {
		return err
	}
	for _, sid := range subtree {
		if sid == *parentID {
			return ErrCollectionCycle
		}
	}
	parentDepth, err := CollectionDepth(*parentID)
	if err != nil {
		return err
	}
	if parentDepth+height > MaxCollectionDepth {
		return ErrCollectionTooDeep
	}
	return execMove(id, ownerID, parentID)
}

func execMove(id, ownerID string, parentID *string) error {
	var nextOrder int
	if err := DB.QueryRow(`
		SELECT COALESCE(MAX(sort_order), -1) + 1
		FROM collections
		WHERE owner_id = $1 AND parent_id IS NOT DISTINCT FROM $2 AND id <> $3
	`, ownerID, parentID, id).Scan(&nextOrder); err != nil {
		return err
	}
	res, err := DB.Exec(`
		UPDATE collections SET parent_id = $3, sort_order = $4, updated_at = NOW()
		WHERE id = $1 AND owner_id = $2
	`, id, ownerID, parentID, nextOrder)
	if err != nil {
		// The unique index is the only remaining way this fails, and it means
		// the destination already holds a sibling with this name.
		if strings.Contains(err.Error(), "collections_owner_parent_name") {
			return ErrCollectionNameTaken
		}
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrCollectionNotFound
	}
	return nil
}

// ReorderCollections replaces the order of one sibling group. The caller must
// send every sibling exactly once; rejecting partial lists prevents a stale
// browser from silently dropping a collection from the displayed order.
func ReorderCollections(ownerID string, ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	tx, err := DB.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck

	var currentParent sql.NullString
	if err := tx.QueryRow(`SELECT parent_id FROM collections WHERE owner_id = $1 AND id = $2`, ownerID, ids[0]).Scan(&currentParent); err != nil {
		if err == sql.ErrNoRows {
			return ErrCollectionNotFound
		}
		return err
	}
	var expected int
	if err := tx.QueryRow(`
		SELECT COUNT(*) FROM collections
		WHERE owner_id = $1 AND id = ANY($2) AND parent_id IS NOT DISTINCT FROM $3
	`, ownerID, pq.Array(ids), nullStringValue(currentParent)).Scan(&expected); err != nil {
		return err
	}
	if expected != len(ids) {
		return ErrCollectionNotFound
	}
	seen := make(map[string]struct{}, len(ids))
	for i, id := range ids {
		if _, ok := seen[id]; ok {
			return ErrCollectionNameTaken
		}
		seen[id] = struct{}{}
		if _, err := tx.Exec(`UPDATE collections SET sort_order = $3, updated_at = NOW() WHERE owner_id = $1 AND id = $2`, ownerID, id, i); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func nullStringValue(value sql.NullString) any {
	if value.Valid {
		return value.String
	}
	return nil
}

// ArchiveCollection archives or restores a collection and all of its
// descendants. Documents remain in place and can be restored with the same
// operation; archived rows are simply excluded from chat suggestions and
// discovery.
func ArchiveCollection(id, ownerID string, archived bool) error {
	value := any(nil)
	if archived {
		value = time.Now()
	}
	res, err := DB.Exec(`
		UPDATE collections SET archived_at = $3, updated_at = NOW()
		WHERE owner_id = $1 AND id IN (
			WITH RECURSIVE subtree AS (
				SELECT id FROM collections WHERE id = $2 AND owner_id = $1
				UNION ALL
				SELECT c.id FROM collections c JOIN subtree s ON c.parent_id = s.id
			)
			SELECT id FROM subtree
		)
	`, ownerID, id, value)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrCollectionNotFound
	}
	return nil
}

// RenameCollection renames a collection owned by ownerID.
func RenameCollection(id, ownerID, newName string) error {
	res, err := DB.Exec(`
		UPDATE collections SET name = $3, updated_at = NOW()
		WHERE id = $1 AND owner_id = $2
	`, id, ownerID, newName)
	if err != nil {
		if strings.Contains(err.Error(), "collections_owner_parent_name") {
			return ErrCollectionNameTaken
		}
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

// DeleteCollection removes a collection owned by ownerID, lifting its children
// up to take its place.
//
// parent_id cascades, so without this the whole subtree would disappear with
// the row, and with it the collection rows of papers nobody asked to delete.
func DeleteCollection(id, ownerID string) error {
	col, err := GetCollectionByID(id)
	if err != nil {
		return err
	}
	if col == nil || col.OwnerID != ownerID {
		return nil
	}
	children, err := ListChildCollections(id)
	if err != nil {
		return err
	}

	// The promotion and the delete are one step. Half of it — children lifted
	// but the row still there, or the row gone and its children cascaded away
	// with it — is a library the user cannot put back together.
	tx, err := DB.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck // no-op once the tx is committed

	// Out of discovery with this collection, the children stay out without it.
	if _, err := tx.Exec(`
		INSERT INTO discovery_excluded_collections (user_id, collection_id)
		SELECT e.user_id, c.id
		FROM discovery_excluded_collections e
		JOIN collections c ON c.parent_id = e.collection_id
		WHERE e.collection_id = $1
		ON CONFLICT DO NOTHING
	`, id); err != nil {
		return err
	}
	for _, child := range children {
		// A promoted child can collide with a collection that already sits
		// where it is going: two collections named "Drafts", one inside the
		// collection being deleted. The unique index would abort the delete,
		// so the newcomer is given a free name instead. Renaming a collection
		// is visible and reversible; refusing the delete, or losing the
		// subtree to the cascade, is neither.
		name, err := freeSiblingName(tx, ownerID, col.ParentID, child.Name)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(`
			UPDATE collections SET parent_id = $2, name = $3, updated_at = NOW()
			WHERE id = $1 AND owner_id = $4
		`, child.ID, col.ParentID, name, ownerID); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(`DELETE FROM collections WHERE id = $1 AND owner_id = $2`, id, ownerID); err != nil {
		return err
	}
	return tx.Commit()
}

// freeSiblingName returns name, or the first "name (2)", "name (3)" … that no
// collection already holds under parentID.
func freeSiblingName(tx *sql.Tx, ownerID string, parentID *string, name string) (string, error) {
	for attempt := 1; attempt <= 50; attempt++ {
		candidate := name
		if attempt > 1 {
			candidate = fmt.Sprintf("%s (%d)", name, attempt)
		}
		var taken bool
		err := tx.QueryRow(`
			SELECT EXISTS (
				SELECT 1 FROM collections
				WHERE owner_id = $1 AND name = $3
				  AND COALESCE(parent_id, '00000000-0000-0000-0000-000000000000'::uuid)
				      = COALESCE($2::uuid, '00000000-0000-0000-0000-000000000000'::uuid)
			)`, ownerID, parentID, candidate).Scan(&taken)
		if err != nil {
			return "", err
		}
		if !taken {
			return candidate, nil
		}
	}
	return "", fmt.Errorf("no free name for collection %q", name)
}

// ListChildCollections returns the collections directly nested inside id.
func ListChildCollections(id string) ([]Collection, error) {
	rows, err := DB.Query(`SELECT `+collectionColumns+`
		FROM collections WHERE parent_id = $1 ORDER BY name ASC`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Collection
	for rows.Next() {
		c, err := scanCollection(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *c)
	}
	return out, rows.Err()
}

// ListSharedCollectionsForUser returns the topmost collections shared with the
// user via accepted memberships. Their descendants are nested in Children so
// the client can render the full tree without treating every descendant as a
// separate share. A nested membership is folded into its shared ancestor.
func ListSharedCollectionsForUser(userID string) ([]SharedCollection, error) {
	rows, err := DB.Query(`
		SELECT c.id, c.name, c.owner_id,
		       COALESCE(NULLIF(u.username, ''), c.owner_id) AS owner_name,
		       '' AS owner_avatar,
		       cm.permission
		FROM collection_members cm
		JOIN collections c ON c.id = cm.collection_id
		LEFT JOIN users u ON u.user_id = c.owner_id
		WHERE cm.user_id = $1
		ORDER BY c.name ASC
	`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []SharedCollection
	for rows.Next() {
		var sc SharedCollection
		if err := rows.Scan(&sc.ID, &sc.Name, &sc.OwnerID, &sc.OwnerName, &sc.OwnerAvatar, &sc.Permission); err != nil {
			return nil, err
		}
		out = append(out, sc)
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	// A reader can accept both a parent link and a more permissive child link.
	// Keep the topmost membership as the tree root — attaching the child below
	// it avoids rendering the same collection twice — and calculate each
	// descendant's effective permission below.
	memberRoots := make(map[string]struct{}, len(out))
	for _, shared := range out {
		memberRoots[shared.ID] = struct{}{}
	}
	visibleRoots := out[:0]
	for _, shared := range out {
		ancestors, err := CollectionAncestorIDs(shared.ID)
		if err != nil {
			return nil, err
		}
		hasSharedAncestor := false
		for _, ancestorID := range ancestors {
			if _, ok := memberRoots[ancestorID]; ok {
				hasSharedAncestor = true
				break
			}
		}
		if !hasSharedAncestor {
			visibleRoots = append(visibleRoots, shared)
		}
	}
	out = visibleRoots

	for i := range out {
		count, err := CountDocumentsByCollectionID(out[i].ID)
		if err != nil {
			return nil, err
		}
		out[i].DocumentCount = count
		if err := attachSharedCollectionChildren(&out[i], userID); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// attachSharedCollectionChildren adds every nested collection below a shared
// root. The root itself is kept as the returned share, so callers that load
// documents or leave a share continue to address the actual membership row.
func attachSharedCollectionChildren(root *SharedCollection, userID string) error {
	rows, err := DB.Query(`
		WITH RECURSIVE subtree AS (
			SELECT id, name, owner_id, parent_id FROM collections WHERE id = $1
			UNION
			SELECT c.id, c.name, c.owner_id, c.parent_id
			FROM collections c JOIN subtree s ON c.parent_id = s.id
		)
		SELECT id, name, owner_id, parent_id FROM subtree
		WHERE id <> $1
		ORDER BY parent_id, name ASC
	`, root.ID)
	if err != nil {
		return err
	}
	// Read the whole result set before the per-child lookups below: each of
	// those takes a pool connection of its own, and doing them while these
	// rows still hold one would need two connections per call. Under a small
	// pool, enough concurrent calls would each hold one and wait forever for
	// the second.
	type subtreeRow struct {
		child    SharedCollection
		parentID sql.NullString
	}
	var subtree []subtreeRow
	for rows.Next() {
		var r subtreeRow
		if err := rows.Scan(&r.child.ID, &r.child.Name, &r.child.OwnerID, &r.parentID); err != nil {
			rows.Close()
			return err
		}
		subtree = append(subtree, r)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}

	childrenByParent := make(map[string][]SharedCollection)
	for _, r := range subtree {
		child, parentID := r.child, r.parentID
		child.OwnerName = root.OwnerName
		child.OwnerAvatar = root.OwnerAvatar
		// A child can have an additional direct membership with stronger access
		// than the shared parent. The UI must see the same effective permission
		// that the authorization checks enforce.
		permission, err := EffectiveMemberPermission(userID, child.ID)
		if err != nil {
			return err
		}
		child.Permission = permission
		if parentID.Valid {
			child.ParentID = parentID.String
		}
		count, err := CountDocumentsByCollectionID(child.ID)
		if err != nil {
			return err
		}
		child.DocumentCount = count
		if parentID.Valid {
			childrenByParent[parentID.String] = append(childrenByParent[parentID.String], child)
		}
	}

	var attach func(*SharedCollection)
	attach = func(node *SharedCollection) {
		node.Children = childrenByParent[node.ID]
		for i := range node.Children {
			attach(&node.Children[i])
		}
	}
	attach(root)
	return nil
}

// CollectionPreviewTree returns the names and direct paper counts in the
// subtree rooted at collectionID. It is safe for the unauthenticated share
// landing page because it contains no document or user data.
func CollectionPreviewTree(collectionID string) (*CollectionPreview, error) {
	rows, err := DB.Query(`
		WITH RECURSIVE subtree AS (
			SELECT id, name, parent_id FROM collections WHERE id = $1
			UNION
			SELECT c.id, c.name, c.parent_id
			FROM collections c JOIN subtree s ON c.parent_id = s.id
		)
		SELECT s.id, s.name, s.parent_id, COUNT(d.id)
		FROM subtree s
		LEFT JOIN document_collections dc ON dc.collection_id = s.id
		LEFT JOIN documents d ON d.deleted_at IS NULL AND (d.id = dc.document_id OR d.collection_id = s.id)
		GROUP BY s.id, s.name, s.parent_id
		ORDER BY s.parent_id, s.name ASC
	`, collectionID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	type previewNode struct {
		id, parentID string
		node         CollectionPreview
	}
	nodes := make(map[string]*previewNode)
	var ordered []*previewNode
	for rows.Next() {
		var id, name string
		var parentID sql.NullString
		var count int
		if err := rows.Scan(&id, &name, &parentID, &count); err != nil {
			return nil, err
		}
		n := &previewNode{id: id, node: CollectionPreview{Name: name, DocumentCount: count}}
		if parentID.Valid {
			n.parentID = parentID.String
		}
		nodes[id] = n
		ordered = append(ordered, n)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	root := nodes[collectionID]
	if root == nil {
		return nil, sql.ErrNoRows
	}
	for _, n := range ordered {
		if n.id == collectionID || n.parentID == "" {
			continue
		}
		if parent := nodes[n.parentID]; parent != nil {
			parent.node.Children = append(parent.node.Children, n.node)
		}
	}
	return &root.node, nil
}

// InCollectionSubtreeByPath is the SQL predicate for "this document is filed
// in one of these collections, or in a collection nested inside one of them".
//
// column is the documents column holding the collection path; param is the
// placeholder carrying a text[] of paths. It is written as a prefix test on
// the path rather than a subtree of ids so it can be spliced into queries that
// already filter by name, and left() rather than LIKE so a collection whose
// name contains "%" or "_" matches only itself.
func InCollectionSubtreeByPath(column, param string) string {
	return `EXISTS (
		SELECT 1 FROM unnest(` + param + `::text[]) AS scope(path)
		WHERE ` + column + ` = scope.path
		   OR left(` + column + `, length(scope.path) + 1) = scope.path || '` + CollectionPathSeparator + `'
	)`
}

// memberCollectionIDs is the set of collections a user reaches through a
// membership: the ones actually shared with them, and everything nested inside
// those. $1 is the user id.
//
// Every query that asks "which documents can this user see" splices this in, so
// that a share on a parent means the same thing to discovery, the citation
// graph and the activity feed as it does to the library. A plain membership
// lookup would show a collaborator the papers of the collection they were
// given and silently hide the ones a level below it.
//
// UNION rather than UNION ALL: the recursion then terminates even if a cycle
// were ever written, which nothing is allowed to do but which a read path must
// not hang on.
const memberCollectionIDs = `(
	WITH RECURSIVE shared AS (
		SELECT cm.collection_id AS id FROM collection_members cm WHERE cm.user_id = $1
		UNION
		SELECT c.id FROM collections c JOIN shared s ON c.parent_id = s.id
	)
	SELECT id FROM shared
)`

// EffectiveMemberPermission returns the strongest membership a user holds on a
// collection or on any collection above it, and the empty string when they hold
// none.
//
// This is the whole of "a share on a parent grants access to its subtree": the
// authz rules stay pure and take the resolved permission as a fact, and this is
// where that fact is assembled.
func EffectiveMemberPermission(userID, collectionID string) (string, error) {
	if userID == "" || collectionID == "" {
		return "", nil
	}
	var permission sql.NullString
	err := DB.QueryRow(`
		WITH RECURSIVE up AS (
			SELECT c.id, c.parent_id, 1 AS depth FROM collections c WHERE c.id = $2
			UNION ALL
			SELECT c.id, c.parent_id, up.depth + 1
			FROM collections c JOIN up ON c.id = up.parent_id
			WHERE up.depth < $3
		)
		SELECT MAX(cm.permission) FROM collection_members cm
		JOIN up ON up.id = cm.collection_id
		WHERE cm.user_id = $1 AND cm.permission IN ('read', 'write')
	`, userID, collectionID, MaxCollectionDepth).Scan(&permission)
	if err != nil {
		return "", err
	}
	// 'write' sorts after 'read', so MAX() is the strongest permission held
	// anywhere on the path to the root.
	if !permission.Valid {
		return "", nil
	}
	return permission.String, nil
}

// UserHasCollectionAccess checks whether userID has at least requiredPerm on
// the given collection. Returns true if the user is the owner, or holds a
// sufficient membership on the collection or on any collection above it.
func UserHasCollectionAccess(userID, collectionID, requiredPerm string) (bool, error) {
	var ownerID string
	err := DB.QueryRow(`SELECT owner_id FROM collections WHERE id = $1`, collectionID).Scan(&ownerID)
	if err == sql.ErrNoRows {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if ownerID == userID {
		return true, nil
	}
	permission, err := EffectiveMemberPermission(userID, collectionID)
	if err != nil {
		return false, err
	}
	if permission == "" {
		return false, nil
	}
	return requiredPerm == "read" || permission == "write", nil
}

// MayFileInto reports whether userID may file a paper into collectionID now.
// Routes check write access when an upload or import starts, but the job can
// file much later (queued, paused for review, retried), after the owner has
// removed the member or made them a reader, so workers ask again at the moment
// of filing. A failed lookup counts as no.
func MayFileInto(userID, collectionID string) bool {
	ok, err := UserHasCollectionAccess(userID, collectionID, "write")
	return err == nil && ok
}

// GetCollectionForDocument resolves the collection for a document via collection_id.
func GetCollectionForDocument(docID string) (*Collection, error) {
	c, err := scanCollection(DB.QueryRow(`
		SELECT `+prefixedCollectionColumns+`
		FROM collections c
		JOIN documents d ON d.collection_id = c.id
		WHERE d.id = $1
	`, docID))
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return c, nil
}

const prefixedCollectionColumns = `c.id, c.owner_id, c.name, c.parent_id, c.folder_id, c.sort_order, c.archived_at, c.created_at, c.updated_at`

// EnsureCollection upserts a collection row for the given owner and path,
// returning its ID. This should be called when documents are created or moved to
// keep the collections table in sync with documents.collection.
//
// The argument is a path, so filing a paper into "Thesis/Related Work" creates
// the levels it needs; a plain name with no separator is a root collection.
func EnsureCollection(ownerID, name string) (string, error) {
	return EnsureCollectionPath(ownerID, name)
}

// EnsureCollectionPath resolves a path to a collection id, creating any level
// along the way that does not exist yet.
func EnsureCollectionPath(ownerID, path string) (string, error) {
	if strings.TrimSpace(path) == "" {
		return "", nil
	}
	// An existing collection whose own name contains a separator wins over
	// reading the same string as a path, so legacy names keep resolving to
	// themselves instead of being split into a new tree beside them.
	if existing, err := ResolveCollectionPath(ownerID, path); err == nil && existing != nil {
		return existing.ID, nil
	}

	segments := SplitCollectionPath(path)
	if len(segments) == 0 {
		return "", nil
	}
	if len(segments) > MaxCollectionDepth {
		return "", ErrCollectionTooDeep
	}
	var parentID *string
	for _, segment := range segments {
		col, err := CreateCollectionUnder(ownerID, segment, parentID)
		if err != nil {
			return "", err
		}
		id := col.ID
		parentID = &id
	}
	return *parentID, nil
}

// ResolveCollectionTarget resolves the collection a paper is being filed into,
// creating any level of the path that does not exist yet, and returns its id
// together with the path text the document row should carry.
//
// The two have to agree. The id is what every collection-scoped read filters
// on; the path is what the library's tabs match against. A row whose text is
// the string someone typed — "Thesis / Related Work", say — belongs to a
// collection no tab draws, so the paper disappears from the library while
// still counting in that collection's totals.
//
// An empty target is the uncategorized case: no id and no text, which callers
// write as-is to clear both.
func ResolveCollectionTarget(ownerID, requested string) (collectionID, path string, err error) {
	requested = strings.TrimSpace(requested)
	if requested == "" {
		return "", "", nil
	}
	id, err := EnsureCollectionPath(ownerID, requested)
	if err != nil {
		return "", requested, err
	}
	if id == "" {
		return "", requested, nil
	}
	canonical, err := CollectionPath(id)
	if err != nil {
		return id, requested, err
	}
	if canonical == "" {
		return id, requested, nil
	}
	return id, canonical, nil
}

// SyncDocumentCollectionID sets documents.collection_id for the given document.
// An empty collectionID clears it: a paper moved out of every collection has
// to lose the id as well as the name, or it goes on counting towards the
// collection it left — in its document count, in a collaborator's listing, and
// in a chat scoped to it.
func SyncDocumentCollectionID(docID, collectionID string) error {
	if collectionID == "" {
		return SetDocumentCollections(docID, nil, "")
	}
	return SetDocumentCollections(docID, []string{collectionID}, collectionID)
}

// DocumentCollectionPath is one document whose denormalized collection text has
// just been rewritten, and the path it now carries.
type DocumentCollectionPath struct {
	DocID string
	Path  string
}

// SyncSubtreeDocumentPaths rewrites documents.collection for every document in
// the subtree rooted at rootID, and returns the documents it changed.
//
// documents.collection holds the display path, not just the leaf name, because
// the library filter, the search facets and the bibliography routes all address
// a collection by that text and a bare name stops being unique once collections
// nest. Renaming or moving a collection therefore has to rewrite its
// descendants' documents too; the returned rows are what the caller feeds to
// the Qdrant payload queue.
func SyncSubtreeDocumentPaths(rootID string) ([]DocumentCollectionPath, error) {
	rootPath, err := CollectionPath(rootID)
	if err != nil {
		return nil, err
	}
	if rootPath == "" {
		return nil, nil
	}
	rows, err := DB.Query(`
		WITH RECURSIVE tree AS (
			SELECT id, $2::text AS path, 1 AS depth FROM collections WHERE id = $1
			UNION ALL
			SELECT c.id, t.path || $3 || c.name, t.depth + 1
			FROM collections c JOIN tree t ON c.parent_id = t.id
			WHERE t.depth < $4
		)
		UPDATE documents d
		SET collection = t.path, updated_at = NOW()
		FROM tree t
		WHERE d.collection_id = t.id AND d.collection IS DISTINCT FROM t.path
		RETURNING d.id, d.collection
	`, rootID, rootPath, CollectionPathSeparator, MaxCollectionDepth)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []DocumentCollectionPath
	for rows.Next() {
		var row DocumentCollectionPath
		if err := rows.Scan(&row.DocID, &row.Path); err != nil {
			return nil, err
		}
		out = append(out, row)
	}
	return out, rows.Err()
}

// RelabelCollectionTextPaths rewrites the denormalized collection path of the
// documents that carry it as text but have no collection_id, moving oldPath —
// and anything below it — onto newPath. It returns the documents it changed.
//
// SyncSubtreeDocumentPaths cannot reach these: it walks the collection tree and
// matches on collection_id, and these rows have none. They exist because
// filing a paper writes the text and the id separately, and the id can fail to
// resolve; a rename that left them behind would strand the old path in the
// library as a phantom collection holding papers that had moved.
func RelabelCollectionTextPaths(ownerID, oldPath, newPath string) ([]DocumentCollectionPath, error) {
	if oldPath == "" || oldPath == newPath {
		return nil, nil
	}
	rows, err := DB.Query(`
		UPDATE documents
		SET collection = $3 || substring(collection from length($2) + 1), updated_at = NOW()
		WHERE user_id = $1 AND collection_id IS NULL
		  AND (collection = $2 OR left(collection, length($2) + 1) = $2 || $4)
		RETURNING id, collection
	`, ownerID, oldPath, newPath, CollectionPathSeparator)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []DocumentCollectionPath
	for rows.Next() {
		var row DocumentCollectionPath
		if err := rows.Scan(&row.DocID, &row.Path); err != nil {
			return nil, err
		}
		out = append(out, row)
	}
	return out, rows.Err()
}

// ListDocumentsByCollectionIDForUser returns all documents in a collection and
// everything nested under it, with read_later/read_later_added_at reflecting the
// requesting user's own shared read-later set (so collaborators see their own
// Read Later state on shared papers rather than the owner's).
func ListDocumentsByCollectionIDForUser(collectionID, userID string) ([]Document, error) {
	ids, err := CollectionSubtreeIDs(collectionID)
	if err != nil {
		return nil, err
	}
	if len(ids) == 0 {
		return nil, nil
	}
	rows, err := DB.Query(`
		SELECT d.id, d.file_name, d.description, d.authors, d.version, d.user_name, d.user_id,
		       d.chunk_count, d.page_count, d.is_research_paper, d.collection, d.collection_id,
		       d.dblp_rec, d.dblp_checked_at,
		       d.venue, d.venue_type, d.pub_year, d.pages, d.volume, d.number, d.publisher, d.doi, d.bibtex_url,
		       d.citation_count, d.citation_count_fetched_at, d.abstract,
		       (srl.document_id IS NOT NULL) AS read_later, srl.added_at,
		       (COALESCE(d.pdf_blob_name, '') <> ''), d.item_type, d.pdf_origin, d.embedding_skipped,
		       -- Only a web page's address is shared: it is what the page is
		       -- cited by. Any other row's source can be a local file path.
		       CASE WHEN d.item_type IN ('webpage', 'blogPost', 'forumPost') THEN COALESCE(d.source_url, '') ELSE '' END,
		       d.access_date, d.pub_date, d.csl_fields, d.field_sources, d.import_state,
		       d.created_at, d.updated_at
		FROM documents d
		LEFT JOIN shared_read_later srl
		       ON srl.document_id = d.id AND srl.user_id = $2
		WHERE d.deleted_at IS NULL AND d.import_state <> 'writing' AND (d.collection_id::text = ANY($1) OR EXISTS (
			SELECT 1 FROM document_collections dc
			WHERE dc.document_id = d.id AND dc.collection_id::text = ANY($1)
		))
		ORDER BY d.created_at DESC
	`, pq.Array(ids), userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Document
	for rows.Next() {
		var d Document
		var hasPDF bool
		var workFields, fieldSources []byte
		if err := rows.Scan(
			&d.ID, &d.FileName, &d.Description, &d.Authors, &d.Version, &d.UserName, &d.UserID,
			&d.ChunkCount, &d.PageCount, &d.IsResearchPaper, &d.Collection, &d.CollectionID,
			&d.DblpRec, &d.DblpCheckedAt,
			&d.Venue, &d.VenueType, &d.PubYear, &d.Pages, &d.Volume, &d.Number, &d.Publisher, &d.DOI, &d.BibtexURL,
			&d.CitationCount, &d.CitationCountFetchedAt, &d.Abstract,
			&d.ReadLater, &d.ReadLaterAddedAt,
			&hasPDF, &d.ItemType, &d.PDFOrigin, &d.EmbeddingSkipped,
			&d.SourceURL, &d.AccessDate, &d.PubDate, &workFields, &fieldSources, &d.ImportState,
			&d.CreatedAt, &d.UpdatedAt,
		); err != nil {
			return nil, err
		}
		d.HasPDF = boolPtr(hasPDF)
		d.WorkFields = decodeWorkFields(workFields)
		d.FieldSources = decodeFieldSources(fieldSources)
		out = append(out, d)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if err := AttachDocumentCollections(out); err != nil {
		return nil, err
	}
	if err := ScopeDocumentCollections(userID, out); err != nil {
		return nil, err
	}
	return out, nil
}
