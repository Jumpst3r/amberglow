package db

import (
	"sort"
	"strings"

	"github.com/lib/pq"
)

// ── Collections kept out of discovery ───────────────────────────────────────
//
// A reader can take a collection out of discovery: it is not ranked, has no
// feed, and gives the library, the overview and the digest no picks. The choice
// covers everything nested in the collection and never what the collection is
// nested in: a parent keeps its own feed, still drawn from its whole subtree.
//
// Choices are stored by collection id, so they follow a rename or a move.
// Discovery names a collection by its path, so they are read back as paths.

// discoveryScopeIDs is the set of collections discovery can name to a user: the
// ones they own, the ones they reach through a membership, and the ones above
// those, whose names are part of the path. $1 is the user id.
const discoveryScopeIDs = `(
	WITH RECURSIVE above AS (
		SELECT c.id, c.parent_id FROM collections c
		JOIN collection_members cm ON cm.collection_id = c.id
		WHERE cm.user_id = $1
		UNION
		SELECT c.id, c.parent_id FROM collections c JOIN above a ON c.id = a.parent_id
	)
	SELECT id FROM collections WHERE owner_id = $1
	UNION SELECT id FROM above
	UNION SELECT id FROM ` + memberCollectionIDs + ` AS member(id)
)`

// DiscoveryExclusions are the collection paths a reader took out of discovery,
// sorted. Each stands for itself and everything nested in it.
type DiscoveryExclusions []string

// Covers reports whether a collection is out of discovery, by its own choice or
// that of a collection above it. The unfiled bucket ("") never is.
func (e DiscoveryExclusions) Covers(collection string) bool {
	for _, path := range e {
		if collection == path || strings.HasPrefix(collection, path+CollectionPathSeparator) {
			return true
		}
	}
	return false
}

// GetDiscoveryExclusions returns the collections the reader took out of
// discovery. One they no longer have access to is left out, so a share that
// ended cannot hide a collection of their own that has the same name.
func GetDiscoveryExclusions(userID string) (DiscoveryExclusions, error) {
	rows, err := DB.Query(`
		SELECT collection_id::text FROM discovery_excluded_collections
		WHERE user_id = $1 AND collection_id IN `+discoveryScopeIDs, userID)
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
	if err := rows.Err(); err != nil {
		return nil, err
	}
	paths, err := CollectionPathsByID(ids)
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	out := DiscoveryExclusions{}
	for _, p := range paths {
		if p != "" && !seen[p] {
			seen[p] = true
			out = append(out, p)
		}
	}
	sort.Strings(out)
	return out, nil
}

// SetDiscoveryExcluded takes a collection, named by its path, out of discovery
// or puts it back, and returns the reader's exclusions afterwards. A path may
// name both a collection of theirs and one shared with them; discovery shows
// those as one, so the choice is recorded for both. ErrCollectionNotFound when
// the path names none.
func SetDiscoveryExcluded(userID, collection string, excluded bool) (DiscoveryExclusions, error) {
	ids, err := discoveryCollectionIDs(userID, collection)
	if err != nil {
		return nil, err
	}
	if len(ids) == 0 {
		return nil, ErrCollectionNotFound
	}
	if !excluded {
		if _, err := DB.Exec(`
			DELETE FROM discovery_excluded_collections
			WHERE user_id = $1 AND collection_id = ANY($2::uuid[])`, userID, pq.Array(ids)); err != nil {
			return nil, err
		}
		return GetDiscoveryExclusions(userID)
	}
	if _, err := DB.Exec(`
		INSERT INTO discovery_excluded_collections (user_id, collection_id)
		SELECT $1, id FROM unnest($2::uuid[]) AS id
		ON CONFLICT DO NOTHING`, userID, pq.Array(ids)); err != nil {
		return nil, err
	}
	// Ranking passes already queued for it would be spent on nothing.
	if _, err := DB.Exec(`
		DELETE FROM discovery_ranking_queue
		WHERE user_id = $1 AND `+InCollectionSubtreeByPath("collection", "$2"),
		userID, pq.Array([]string{collection})); err != nil {
		return nil, err
	}
	return GetDiscoveryExclusions(userID)
}

// discoveryCollectionIDs resolves a path to the collections it names in the
// reader's discovery.
func discoveryCollectionIDs(userID, collection string) ([]string, error) {
	if collection == "" {
		return nil, nil
	}
	rows, err := DB.Query(`SELECT id::text FROM `+discoveryScopeIDs+` AS scope(id)`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var all []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		all = append(all, id)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	paths, err := CollectionPathsByID(all)
	if err != nil {
		return nil, err
	}
	var out []string
	for id, p := range paths {
		if p == collection {
			out = append(out, id)
		}
	}
	return out, nil
}
