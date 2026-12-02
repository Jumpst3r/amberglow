package db

import (
	"database/sql"
	"fmt"
	"strings"

	"github.com/Jumpst3r/amberglow/backend/logging"
	"github.com/lib/pq"
)

// CollectionFolder is a per-user visual grouping for owned collections. It
// carries no access-control meaning and is never included in share metadata.
type CollectionFolder struct {
	ID        string `json:"id"`
	OwnerID   string `json:"owner_id"`
	Name      string `json:"name"`
	SortOrder int    `json:"sort_order"`
}

// ListCollectionFolders returns only folders owned by ownerID.
func ListCollectionFolders(ownerID string) ([]CollectionFolder, error) {
	rows, err := DB.Query(`
		SELECT id, owner_id, name, sort_order
		FROM collection_folders
		WHERE owner_id = $1
		ORDER BY sort_order ASC, name ASC
	`, ownerID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []CollectionFolder
	for rows.Next() {
		var folder CollectionFolder
		if err := rows.Scan(&folder.ID, &folder.OwnerID, &folder.Name, &folder.SortOrder); err != nil {
			return nil, err
		}
		out = append(out, folder)
	}
	return out, rows.Err()
}

func CreateCollectionFolder(ownerID, name string) (*CollectionFolder, error) {
	var folder CollectionFolder
	err := DB.QueryRow(`
		INSERT INTO collection_folders (owner_id, name, sort_order)
		VALUES ($1, $2, COALESCE((SELECT MAX(sort_order) + 1 FROM collection_folders WHERE owner_id = $1), 0))
		ON CONFLICT (owner_id, name) DO UPDATE SET updated_at = NOW()
		RETURNING id, owner_id, name, sort_order
	`, ownerID, name).Scan(&folder.ID, &folder.OwnerID, &folder.Name, &folder.SortOrder)
	if err != nil {
		return nil, err
	}
	return &folder, nil
}

func RenameCollectionFolder(ownerID, id, name string) error {
	res, err := DB.Exec(`
		UPDATE collection_folders SET name = $3, updated_at = NOW()
		WHERE id = $1 AND owner_id = $2
	`, id, ownerID, name)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

func DeleteCollectionFolder(ownerID, id string) error {
	res, err := DB.Exec(`DELETE FROM collection_folders WHERE id = $1 AND owner_id = $2`, id, ownerID)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

// SetCollectionFolder places one owned collection in one of the owner's
// folders. A blank folderID removes it from folders.
func SetCollectionFolder(ownerID, collectionID, folderID string) error {
	if folderID == "" {
		_, err := DB.Exec(`UPDATE collections SET folder_id = NULL, updated_at = NOW() WHERE id = $1 AND owner_id = $2`, collectionID, ownerID)
		return err
	}
	var exists bool
	if err := DB.QueryRow(`SELECT EXISTS(SELECT 1 FROM collection_folders WHERE id = $1 AND owner_id = $2)`, folderID, ownerID).Scan(&exists); err != nil {
		return err
	}
	if !exists {
		return sql.ErrNoRows
	}
	res, err := DB.Exec(`UPDATE collections SET folder_id = $3, updated_at = NOW() WHERE id = $1 AND owner_id = $2`, collectionID, ownerID, folderID)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

// SetDocumentCollections replaces the complete membership set atomically.
// primaryCollectionID is retained in documents.collection_id for old clients
// and integrations; it must be one of collectionIDs or empty.
func SetDocumentCollections(documentID string, collectionIDs []string, primaryCollectionID string) error {
	unique := make([]string, 0, len(collectionIDs))
	seen := make(map[string]struct{}, len(collectionIDs))
	for _, id := range collectionIDs {
		id = strings.TrimSpace(id)
		if id == "" {
			continue
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		unique = append(unique, id)
	}
	if primaryCollectionID != "" {
		if _, ok := seen[primaryCollectionID]; !ok {
			return fmt.Errorf("primary collection is not in membership set")
		}
	}
	// The shared collections the paper is leaving, so their members can be
	// told. Read before the rewrite; the ones it stays in are dropped below.
	wasShared, err := sharedCollectionsOfDocument(documentID)
	if err != nil {
		logging.Errorf("document collections: shared collections of %s: %v", documentID, err)
	}
	tx, err := DB.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck
	if _, err := tx.Exec(`DELETE FROM document_collections WHERE document_id = $1`, documentID); err != nil {
		return err
	}
	for _, collectionID := range unique {
		if _, err := tx.Exec(`INSERT INTO document_collections (document_id, collection_id) VALUES ($1, $2)`, documentID, collectionID); err != nil {
			return err
		}
	}
	var primary any
	if primaryCollectionID != "" {
		primary = primaryCollectionID
	}
	if _, err := tx.Exec(`UPDATE documents SET collection_id = $2, updated_at = NOW() WHERE id = $1 AND deleted_at IS NULL`, documentID, primary); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	var left []string
	for _, id := range wasShared {
		if _, stays := seen[id]; !stays {
			left = append(left, id)
		}
	}
	recordDocumentRemoved(documentID, "", left)
	return nil
}

// DocumentCollectionIDs returns direct memberships in stable insertion order.
func DocumentCollectionIDs(documentID string) ([]string, error) {
	rows, err := DB.Query(`SELECT collection_id::text FROM document_collections WHERE document_id = $1 ORDER BY created_at, collection_id`, documentID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// ListCollectionsForDocument returns every direct membership, with a legacy
// fallback for rows written by older integrations before the join table was
// introduced.
func ListCollectionsForDocument(documentID string) ([]Collection, error) {
	rows, err := DB.Query(`
		SELECT c.id, c.owner_id, c.name, c.parent_id, c.folder_id, c.sort_order, c.archived_at, c.created_at, c.updated_at
		FROM collections c
		WHERE c.id IN (SELECT collection_id FROM document_collections WHERE document_id = $1)
		   OR c.id = (SELECT collection_id FROM documents WHERE id = $1 AND deleted_at IS NULL)
		ORDER BY c.created_at, c.id
	`, documentID)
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

// AttachDocumentCollections enriches already-scanned document rows in one
// query, avoiding an N+1 lookup for the library list.
func AttachDocumentCollections(docs []Document) error {
	if len(docs) == 0 {
		return nil
	}
	ids := make([]string, 0, len(docs))
	byID := make(map[string]*Document, len(docs))
	for i := range docs {
		ids = append(ids, docs[i].ID)
		byID[docs[i].ID] = &docs[i]
	}
	rows, err := DB.Query(`
		SELECT dc.document_id::text, dc.collection_id::text, c.name,
		       COALESCE(c.parent_id::text, '')
		FROM document_collections dc
		JOIN collections c ON c.id = dc.collection_id
		WHERE dc.document_id = ANY($1)
		ORDER BY dc.created_at, dc.collection_id
	`, pq.Array(ids))
	if err != nil {
		return err
	}
	// Read every row before resolving paths: the path lookup takes a pool
	// connection of its own, and running it while these rows still hold one
	// needs two connections per call, which a small pool can deadlock on.
	type membership struct{ docID, collectionID string }
	var members []membership
	distinct := make(map[string]bool)
	var collectionList []string
	for rows.Next() {
		var docID, collectionID, name, parentID string
		if err := rows.Scan(&docID, &collectionID, &name, &parentID); err != nil {
			rows.Close()
			return err
		}
		members = append(members, membership{docID, collectionID})
		if !distinct[collectionID] {
			distinct[collectionID] = true
			collectionList = append(collectionList, collectionID)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	// Every path in one query, not one recursive query per collection.
	pathByID, err := CollectionPathsByID(collectionList)
	if err != nil {
		return err
	}
	paths := make(map[string][]string)
	collectionIDs := make(map[string][]string)
	for _, m := range members {
		paths[m.docID] = append(paths[m.docID], pathByID[m.collectionID])
		collectionIDs[m.docID] = append(collectionIDs[m.docID], m.collectionID)
	}
	for id, doc := range byID {
		doc.Collections = paths[id]
		doc.CollectionIDs = collectionIDs[id]
		if doc.Collections == nil {
			doc.Collections = []string{}
		}
		if doc.CollectionIDs == nil {
			doc.CollectionIDs = []string{}
		}
	}
	return nil
}

// CollectionMembershipSQL is the shared read predicate for papers that belong
// to a set of collections. The legacy column is included during rollout so a
// partially migrated deployment remains readable.
func CollectionMembershipSQL(documentAlias, collectionAlias string) string {
	return fmt.Sprintf(`(%s.collection_id = %s.id OR EXISTS (
		SELECT 1 FROM document_collections dc
		WHERE dc.document_id = %s.id AND dc.collection_id = %s.id
	))`, documentAlias, collectionAlias, documentAlias, collectionAlias)
}
