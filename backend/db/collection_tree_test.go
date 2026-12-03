package db

import (
	"reflect"
	"testing"
)

func ptr(s string) *string { return &s }

func TestCollectionPaths(t *testing.T) {
	// thesis
	//   related-work
	//     seminal
	// notes                (a flat library's collection, untouched by nesting)
	cols := []Collection{
		{ID: "thesis", Name: "Thesis"},
		{ID: "related", Name: "Related Work", ParentID: ptr("thesis")},
		{ID: "seminal", Name: "Seminal", ParentID: ptr("related")},
		{ID: "notes", Name: "Notes"},
	}
	want := map[string]string{
		"thesis":  "Thesis",
		"related": "Thesis/Related Work",
		"seminal": "Thesis/Related Work/Seminal",
		"notes":   "Notes",
	}
	if got := CollectionPaths(cols); !reflect.DeepEqual(got, want) {
		t.Errorf("CollectionPaths() = %v, want %v", got, want)
	}
}

// A parent the caller cannot see — a row filtered out of the list, or a pointer
// left dangling — must not make the collection disappear from the library.
func TestCollectionPathsWithMissingParent(t *testing.T) {
	cols := []Collection{{ID: "orphan", Name: "Orphan", ParentID: ptr("gone")}}
	if got := CollectionPaths(cols)["orphan"]; got != "Orphan" {
		t.Errorf("path of an orphaned collection = %q, want %q", got, "Orphan")
	}
}

// Cycles are rejected on every write, so one here means the data is already
// broken; resolving must still terminate rather than hang the library load.
func TestCollectionPathsWithCycleTerminates(t *testing.T) {
	cols := []Collection{
		{ID: "a", Name: "A", ParentID: ptr("b")},
		{ID: "b", Name: "B", ParentID: ptr("a")},
	}
	paths := CollectionPaths(cols)
	if len(paths) != 2 {
		t.Fatalf("CollectionPaths() returned %d paths, want 2", len(paths))
	}
	for id, path := range paths {
		if depth := len(SplitCollectionPath(path)); depth > MaxCollectionDepth {
			t.Errorf("path for %q is %d levels deep, want at most %d", id, depth, MaxCollectionDepth)
		}
	}
}

func TestSplitCollectionPath(t *testing.T) {
	tests := []struct {
		path string
		want []string
	}{
		{"Thesis", []string{"Thesis"}},
		{"Thesis/Related Work", []string{"Thesis", "Related Work"}},
		{"Thesis//Related Work", []string{"Thesis", "Related Work"}},
		{" Thesis / Related Work ", []string{"Thesis", "Related Work"}},
		{"", nil},
		{"/", nil},
	}
	for _, tc := range tests {
		if got := SplitCollectionPath(tc.path); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("SplitCollectionPath(%q) = %v, want %v", tc.path, got, tc.want)
		}
	}
}

func TestParentCollectionPath(t *testing.T) {
	tests := map[string]string{
		"Thesis":                      "",
		"Thesis/Related Work":         "Thesis",
		"Thesis/Related Work/Seminal": "Thesis/Related Work",
	}
	for path, want := range tests {
		if got := ParentCollectionPath(path); got != want {
			t.Errorf("ParentCollectionPath(%q) = %q, want %q", path, got, want)
		}
	}
}
