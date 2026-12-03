package db

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// The frontend keeps its own copy of the item-type table; the two must name
// the same types, in the same order, with the same kinds and labels.
func TestItemTypesMatchFrontend(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "frontend", "src", "lib", "itemTypes.json"))
	if os.IsNotExist(err) {
		t.Skip("frontend not checked out next to the backend")
	}
	if err != nil {
		t.Fatal(err)
	}
	var file struct {
		Types []struct {
			ID    string `json:"id"`
			Kind  string `json:"kind"`
			Label string `json:"label"`
			Pick  bool   `json:"pick"`
		} `json:"types"`
	}
	if err := json.Unmarshal(raw, &file); err != nil {
		t.Fatal(err)
	}
	if len(file.Types) != len(ItemTypes) {
		t.Fatalf("frontend has %d item types, backend %d", len(file.Types), len(ItemTypes))
	}
	for i, ft := range file.Types {
		bt := ItemTypes[i]
		if ft.ID != bt.ID || ft.Kind != string(bt.Kind) || ft.Label != bt.Label || ft.Pick != bt.Pick {
			t.Errorf("item type %d: frontend %+v, backend %+v", i, ft, bt)
		}
	}
}

func TestWebItemTypesAreWebKind(t *testing.T) {
	for id := range WebItemTypes {
		if info, ok := LookupItemType(id); !ok || info.Kind != KindWeb {
			t.Errorf("%s is a web item type but its kind is %q", id, info.Kind)
		}
	}
	for _, info := range ItemTypes {
		if info.Kind == KindWeb && !IsWebItemType(info.ID) {
			t.Errorf("%s is of the web kind but not a web item type", info.ID)
		}
	}
}

func TestKindOf(t *testing.T) {
	cases := []struct {
		name string
		d    Document
		want Kind
	}{
		{"typed report", Document{ItemType: "report", IsResearchPaper: true}, KindDocument},
		{"typed web page", Document{ItemType: "webpage"}, KindWeb},
		{"typed book", Document{ItemType: "bookSection"}, KindBook},
		{"untyped paper", Document{IsResearchPaper: true}, KindPaper},
		{"untyped book", Document{VenueType: "book"}, KindBook},
		{"untyped document", Document{}, KindDocument},
		{"RDF element name", Document{ItemType: "Article", IsResearchPaper: true}, KindPaper},
		{"unknown Zotero type", Document{ItemType: "statute"}, KindDocument},
	}
	for _, c := range cases {
		if got := KindOf(c.d); got != c.want {
			t.Errorf("%s: KindOf = %q, want %q", c.name, got, c.want)
		}
	}
}

// Every type another vocabulary maps to is one the library knows.
func TestForeignItemTypesAreKnown(t *testing.T) {
	for name, m := range map[string]map[string]string{"bibtex": bibtexItemTypes, "ris": risItemTypes, "csl": cslItemTypes} {
		for from, to := range m {
			if !KnownItemType(to) {
				t.Errorf("%s %q maps to unknown item type %q", name, from, to)
			}
		}
	}
	if ItemTypeFromBibTeX("@misc") != "" || ItemTypeFromBibTeX("TechReport") != "report" || ItemTypeFromRIS("rprt") != "report" || ItemTypeFromCSL("speech") != "presentation" {
		t.Error("lookups are not case-insensitive or misc is typed")
	}
}

// Crossref files the papers in LNCS and other proceedings as book chapters.
func TestItemTypeFromCSLRecordProceedingsChapter(t *testing.T) {
	if got := ItemTypeFromCSLRecord("chapter", `["Lecture Notes in Computer Science"]`); got != "conferencePaper" {
		t.Errorf("LNCS chapter = %q", got)
	}
	if got := ItemTypeFromCSLRecord("chapter", "Computer Vision – ECCV 2020: Proceedings, Part I"); got != "conferencePaper" {
		t.Errorf("proceedings chapter = %q", got)
	}
	if got := ItemTypeFromCSLRecord("chapter", "The Oxford Handbook of Ethics"); got != "bookSection" {
		t.Errorf("handbook chapter = %q", got)
	}
}
