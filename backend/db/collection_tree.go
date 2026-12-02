package db

import "strings"

// CollectionPaths computes the display path of every collection in cols,
// keyed by collection id.
//
// It is a pure function over rows already loaded rather than a query per
// collection: the library asks for every collection's path on each load, and
// walking the parent pointers in memory is one round trip instead of one per
// node. A collection whose parent is missing from cols — or which sits in a
// cycle that should not exist — is given its own name, so a broken pointer
// shows the collection at the root instead of dropping it from the library.
func CollectionPaths(cols []Collection) map[string]string {
	byID := make(map[string]Collection, len(cols))
	for _, c := range cols {
		byID[c.ID] = c
	}

	paths := make(map[string]string, len(cols))
	var resolve func(c Collection, depth int) string
	resolve = func(c Collection, depth int) string {
		if path, ok := paths[c.ID]; ok {
			return path
		}
		path := c.Name
		if c.ParentID != nil && depth < MaxCollectionDepth {
			if parent, ok := byID[*c.ParentID]; ok {
				path = resolve(parent, depth+1) + CollectionPathSeparator + c.Name
			}
		}
		paths[c.ID] = path
		return path
	}
	for _, c := range cols {
		resolve(c, 1)
	}
	return paths
}

// CollectionPathDepth reports how many levels a path spans; 1 for a root
// collection.
func CollectionPathDepth(path string) int {
	return len(SplitCollectionPath(path))
}

// ParentCollectionPath returns the path of the collection one level up, and the
// empty string for a root-level path.
func ParentCollectionPath(path string) string {
	segments := SplitCollectionPath(path)
	if len(segments) < 2 {
		return ""
	}
	return strings.Join(segments[:len(segments)-1], CollectionPathSeparator)
}
