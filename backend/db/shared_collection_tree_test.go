package db

import "testing"

func TestFlattenSharedCollectionsIncludesDescendantsWithPaths(t *testing.T) {
	roots := []SharedCollection{{
		ID: "thesis", Name: "Thesis", Children: []SharedCollection{{
			ID: "related", Name: "Related Work", Children: []SharedCollection{{ID: "seminal", Name: "Seminal"}},
		}},
	}}

	entries := FlattenSharedCollections(roots)
	if len(entries) != 3 {
		t.Fatalf("FlattenSharedCollections returned %d entries, want 3", len(entries))
	}
	for i, want := range []struct{ id, path string }{
		{"thesis", "Thesis"},
		{"related", "Thesis/Related Work"},
		{"seminal", "Thesis/Related Work/Seminal"},
	} {
		if entries[i].Collection.ID != want.id || entries[i].Path != want.path {
			t.Errorf("entry %d = (%q, %q), want (%q, %q)", i, entries[i].Collection.ID, entries[i].Path, want.id, want.path)
		}
	}
}
