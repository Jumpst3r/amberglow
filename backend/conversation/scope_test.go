package conversation

import (
	"reflect"
	"testing"
)

func TestCollectionScopeWithDocsIsNotEmpty(t *testing.T) {
	s := CollectionScope{DocIDs: []string{"d1"}}
	if s.Empty() {
		t.Fatal("a scope of hand-picked papers must filter retrieval")
	}
	f := s.Filter()
	if !reflect.DeepEqual(f.DocIDs, []string{"d1"}) || f.Empty() {
		t.Fatalf("filter lost the papers: %+v", f)
	}
}

func TestCollectionScopePromptContext(t *testing.T) {
	cases := []struct {
		scope CollectionScope
		want  string
	}{
		{CollectionScope{}, ""},
		{CollectionScope{Names: []string{"ML", "ML/Vision"}}, "Collection: ML, ML/Vision"},
		{CollectionScope{DocTitles: []string{"Attention", "BERT"}}, "Papers: Attention; BERT"},
		{CollectionScope{Names: []string{"ML"}, DocTitles: []string{"BERT"}}, "Collection: ML\nPapers: BERT"},
	}
	for _, c := range cases {
		if got := c.scope.PromptContext(); got != c.want {
			t.Errorf("PromptContext(%+v) = %q, want %q", c.scope, got, c.want)
		}
	}
}

func TestDedupeStrings(t *testing.T) {
	got := dedupeStrings([]string{"a", " a ", "", "b", "a"})
	if !reflect.DeepEqual(got, []string{"a", "b"}) {
		t.Fatalf("dedupeStrings = %v", got)
	}
}
