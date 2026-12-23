package user

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/Jumpst3r/amberglow/backend/db"
)

func TestConversationSourceDocIDs(t *testing.T) {
	got := conversationSourceDocIDs(json.RawMessage(`[{"doc_id":"a","page":1},{"doc_id":"b"},{"doc_id":"a"},{"doc_id":""}]`))
	if want := []string{"a", "b"}; !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
	if got := conversationSourceDocIDs(json.RawMessage(`not json`)); got != nil {
		t.Errorf("unparseable sources: got %v", got)
	}
}

func TestConversationSourceDocIDsSkipsExternal(t *testing.T) {
	got := conversationSourceDocIDs(json.RawMessage(`[{"doc_id":"external:10.1/x","external":true},{"doc_id":"a"},{"doc_id":"external:10.1/y"}]`))
	if want := []string{"a"}; !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

func TestPublicConversationSourcesHidesFileNames(t *testing.T) {
	raw := json.RawMessage(`[{"doc_id":"a","file_name":"my private notes - draft.pdf","description":"A Paper","score":0.123456789,"page":3},` +
		`{"doc_id":"external:10.1/x","file_name":"An External Paper","external":true}]`)
	out, err := PublicConversationSources(raw, "")
	if err != nil {
		t.Fatal(err)
	}
	var got []map[string]any
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatal(err)
	}
	if got[0]["file_name"] != PublicSourceFileName || got[0]["description"] != "A Paper" || got[0]["score"] != 0.123456789 || got[0]["page"] != float64(3) {
		t.Errorf("library source = %v", got[0])
	}
	if got[1]["file_name"] != "An External Paper" {
		t.Errorf("external source = %v", got[1])
	}
	if _, err := PublicConversationSources(json.RawMessage(`not json`), ""); err == nil {
		t.Error("unparseable sources accepted")
	}
}

func TestShownSourceIndexes(t *testing.T) {
	cases := []struct {
		name       string
		structured string
		want       []int // nil: every source
	}{
		{"a cited answer's references", `{"tldr":"t","parts":[{"markdown":"a {cite:0}","references":[{"source_index":2,"quote":"q"}]},{"markdown":"b","references":[{"source_index":5,"quote":"r"},{"source_index":2,"quote":"s"}]}]}`, []int{2, 5}},
		{"the figures it shows", `{"tldr":"t","parts":[{"markdown":"a {cite:0}","references":[{"source_index":2,"quote":"q"}],"figures":[7]}]}`, []int{2, 7}},
		{"a markdown answer's markers", `{"tldr":"t","markdown":"One [^3 | a quote] and [^1|another]."}`, []int{1, 3}},
		{"no citations: every source shows", `{"tldr":"t","parts":[{"markdown":"a","references":[]}]}`, nil},
		{"no structured answer", ``, nil},
		{"an unreadable answer", `not json`, nil},
		{"a citation whose source cannot be read", `{"parts":[{"references":[{"source_index":2},{"source_index":"two"}]}]}`, nil},
	}
	for _, c := range cases {
		got := shownSourceIndexes(c.structured)
		if c.want == nil {
			if got != nil {
				t.Errorf("%s: got %v, want every source", c.name, got)
			}
			continue
		}
		if len(got) != len(c.want) {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
			continue
		}
		for _, n := range c.want {
			if !got[n] {
				t.Errorf("%s: got %v, want %v", c.name, got, c.want)
			}
		}
	}
}

// A paper research read but the answer does not cite is neither shown nor
// served by a public link, so its licence does not hold the link back
// (UI audit #55); a cited one still does.
func TestPublicLinkShowsOnlyCitedSources(t *testing.T) {
	raw := json.RawMessage(`[{"doc_id":"cited","file_name":"c.pdf","text":"cited passage"},` +
		`{"doc_id":"read-only","file_name":"r.pdf","text":"a passage research set aside"},` +
		`{"doc_id":"external:10.1/x","file_name":"Outside","external":true}]`)
	structured := `{"parts":[{"markdown":"m","references":[{"source_index":1,"quote":"q"},{"source_index":3,"quote":"x"}]}]}`

	out, err := PublicConversationSources(raw, structured)
	if err != nil {
		t.Fatal(err)
	}
	var got []map[string]any
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 {
		t.Fatalf("positions must be kept: %v", got)
	}
	if got[0]["doc_id"] != "cited" || got[0]["file_name"] != PublicSourceFileName {
		t.Errorf("cited source = %v", got[0])
	}
	if got[1]["doc_id"] != "" || got[1]["withheld"] != true || got[1]["text"] != nil {
		t.Errorf("uncited source must be withheld: %v", got[1])
	}
	if got[2]["doc_id"] != "external:10.1/x" {
		t.Errorf("cited external source = %v", got[2])
	}

	conv := &db.Conversation{Sources: raw, StructuredAnswer: structured}
	if ids := PublicConversationDocIDs(conv); len(ids) != 1 || ids[0] != "cited" {
		t.Errorf("served papers = %v, want only the cited one", ids)
	}
	// An answer with no citations to read: every source shows and counts.
	conv.StructuredAnswer = ""
	if ids := PublicConversationDocIDs(conv); len(ids) != 2 {
		t.Errorf("served papers = %v, want both library papers", ids)
	}
}
