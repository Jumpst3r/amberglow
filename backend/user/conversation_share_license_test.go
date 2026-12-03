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
