package user

import (
	"encoding/json"
	"reflect"
	"testing"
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
	out, err := PublicConversationSources(raw)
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
	if _, err := PublicConversationSources(json.RawMessage(`not json`)); err == nil {
		t.Error("unparseable sources accepted")
	}
}
