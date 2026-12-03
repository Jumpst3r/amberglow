package db

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestWorkFieldsMatchFrontend(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "frontend", "src", "lib", "workFields.json"))
	if os.IsNotExist(err) {
		t.Skip("frontend not checked out next to the backend")
	}
	if err != nil {
		t.Fatal(err)
	}
	var file struct {
		Types map[string][]struct {
			Column string `json:"column"`
			Work   string `json:"work"`
		} `json:"types"`
	}
	if err := json.Unmarshal(raw, &file); err != nil {
		t.Fatal(err)
	}
	if len(file.Types) != len(WorkFieldsByType) {
		t.Errorf("frontend has fields for %d types, backend %d", len(file.Types), len(WorkFieldsByType))
	}
	for typ, rows := range file.Types {
		var keys []string
		for _, r := range rows {
			switch {
			case r.Work != "":
				if _, ok := WorkFieldKeys[r.Work]; !ok {
					t.Errorf("%s: work field %q is not in WorkFieldKeys", typ, r.Work)
				}
				keys = append(keys, r.Work)
			default:
				keys = append(keys, r.Column)
			}
		}
		if !slices.Equal(keys, WorkFieldsByType[typ]) {
			t.Errorf("%s: frontend %v, backend %v", typ, keys, WorkFieldsByType[typ])
		}
		if !KnownItemType(typ) {
			t.Errorf("%s is not a known item type", typ)
		}
	}
}
