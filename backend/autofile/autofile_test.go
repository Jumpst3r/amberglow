package autofile

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/llm"
)

func fixture() []candidate {
	return []candidate{
		{Target: Target{ID: "id-ml", Path: "ML"}, samples: []string{"Attention Is All You Need"}, count: 4},
		{Target: Target{ID: "id-ret", Path: "ML/Retrieval"}, samples: []string{"Dense Passage Retrieval"}, count: 7},
		{Target: Target{ID: "id-sh", Path: "Lab reading group", Shared: true, OwnerName: "ada"}, count: 2},
	}
}

func stub(t *testing.T, cands []candidate, answer string, err error) *[]string {
	t.Helper()
	oldChat, oldLoad := chat, loadCandidates
	t.Cleanup(func() { chat, loadCandidates = oldChat, oldLoad })
	cache.Range(func(k, _ any) bool { cache.Delete(k); return true })
	var prompts []string
	loadCandidates = func(string) ([]candidate, error) {
		out := make([]candidate, len(cands))
		copy(out, cands)
		return out, nil
	}
	chat = func(_ context.Context, msgs []llm.Message, model string, _ ...llm.Option) (string, llm.Usage, error) {
		if model != "light" {
			t.Errorf("model = %q, want light", model)
		}
		prompts = append(prompts, msgs[len(msgs)-1].Content)
		return answer, llm.Usage{}, err
	}
	return &prompts
}

func TestSuggestMapsRefToCollection(t *testing.T) {
	prompts := stub(t, fixture(), `{"choice":"c2","confidence":"high","alternatives":["c1","c2","c9"]}`, nil)
	s, err := Suggest(context.Background(), "u", PaperSignal{Title: "ColBERT", Abstract: "late interaction retrieval"})
	if err != nil {
		t.Fatal(err)
	}
	if s.ID != "id-ret" || s.Path != "ML/Retrieval" || s.Confidence != High {
		t.Fatalf("got %+v", s)
	}
	// The choice is never repeated and unknown refs are dropped.
	if len(s.Alternatives) != 1 || s.Alternatives[0].ID != "id-ml" {
		t.Fatalf("alternatives = %+v", s.Alternatives)
	}
	// The model sees aliases, never ids.
	if strings.Contains((*prompts)[0], "id-ret") {
		t.Fatalf("prompt leaks a collection id: %s", (*prompts)[0])
	}
}

func TestSuggestCachesPerPaper(t *testing.T) {
	prompts := stub(t, fixture(), `{"choice":"c1","confidence":"medium","alternatives":[]}`, nil)
	p := PaperSignal{Title: "A paper", CacheKey: "hash-1"}
	for i := 0; i < 3; i++ {
		if _, err := Suggest(context.Background(), "u", p); err != nil {
			t.Fatal(err)
		}
	}
	if len(*prompts) != 1 {
		t.Fatalf("model called %d times, want 1", len(*prompts))
	}
}

func TestSuggestFailuresAreEmpty(t *testing.T) {
	cases := map[string]struct {
		answer string
		err    error
	}{
		"llm error":         {"", errors.New("timeout")},
		"malformed":         {"not json", nil},
		"out of enum":       {`{"choice":"c42","confidence":"high","alternatives":[]}`, nil},
		"bad confidence":    {`{"choice":"c1","confidence":"certain","alternatives":[]}`, nil},
		"forged collection": {`{"choice":"id-ml","confidence":"high","alternatives":[]}`, nil},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			stub(t, fixture(), tc.answer, tc.err)
			s, _ := Suggest(context.Background(), "u", PaperSignal{Title: "x"})
			if s.OK() {
				t.Fatalf("got a suggestion from a bad answer: %+v", s)
			}
		})
	}
}

func TestSuggestNoneAndNoCandidates(t *testing.T) {
	stub(t, fixture(), `{"choice":"none","confidence":"low","alternatives":["c1"]}`, nil)
	s, err := Suggest(context.Background(), "u", PaperSignal{Title: "x"})
	if err != nil || s.OK() || len(s.Alternatives) != 1 {
		t.Fatalf("none: %+v %v", s, err)
	}

	prompts := stub(t, nil, "", nil)
	s, _ = Suggest(context.Background(), "u", PaperSignal{Title: "x"})
	if s.OK() || len(*prompts) != 0 {
		t.Fatalf("no candidates should not call the model")
	}

	prompts = stub(t, fixture(), "", nil)
	Suggest(context.Background(), "u", PaperSignal{})
	if len(*prompts) != 0 {
		t.Fatalf("an empty paper should not call the model")
	}
}

func TestResponseFormatEnumeratesRefs(t *testing.T) {
	c := fixture()
	for i := range c {
		c[i].ref = []string{"c1", "c2", "c3"}[i]
	}
	var f struct {
		JSONSchema struct {
			Schema struct {
				Properties struct {
					Choice struct {
						Enum []string `json:"enum"`
					} `json:"choice"`
				} `json:"properties"`
			} `json:"schema"`
		} `json:"json_schema"`
	}
	if err := json.Unmarshal(responseFormat(c), &f); err != nil {
		t.Fatal(err)
	}
	got := strings.Join(f.JSONSchema.Schema.Properties.Choice.Enum, ",")
	if got != "c1,c2,c3,none" {
		t.Fatalf("enum = %s", got)
	}
}

func TestDecide(t *testing.T) {
	own := Suggestion{Target: Target{ID: "a"}}
	shared := Suggestion{Target: Target{ID: "b", Shared: true}}
	cases := []struct {
		s    Suggestion
		conf Confidence
		mode string
		want Action
	}{
		{own, High, db.AutoFileOn, File},
		{own, High, db.AutoFileSuggest, Propose},
		{own, High, db.AutoFileOff, Ignore},
		{own, Medium, db.AutoFileOn, Propose},
		{own, Low, db.AutoFileOn, Ignore},
		{shared, High, db.AutoFileOn, Propose},
		{shared, Medium, db.AutoFileOn, Propose},
		{Suggestion{}, High, db.AutoFileOn, Ignore},
	}
	for _, tc := range cases {
		s := tc.s
		s.Confidence = tc.conf
		if got := Decide(s, tc.mode); got != tc.want {
			t.Errorf("Decide(%+v, %s) = %v, want %v", s, tc.mode, got, tc.want)
		}
	}
}

func TestShortlistKeepsAncestors(t *testing.T) {
	var cands []candidate
	for i := 0; i < 50; i++ {
		cands = append(cands, candidate{Target: Target{ID: "x", Path: "Misc " + string(rune('A'+i%26)) + string(rune('a'+i/26))}})
	}
	cands = append(cands,
		candidate{Target: Target{ID: "thesis", Path: "Thesis"}},
		candidate{Target: Target{ID: "ret", Path: "Thesis/Retrieval"}, samples: []string{"Dense passage retrieval for open-domain question answering"}},
	)
	out := shortlist(cands, PaperSignal{Title: "Passage retrieval with late interaction"}, 3)
	var haveRet, haveThesis bool
	for _, c := range out {
		haveRet = haveRet || c.ID == "ret"
		haveThesis = haveThesis || c.ID == "thesis"
	}
	if !haveRet || !haveThesis {
		t.Fatalf("shortlist dropped the match or its parent: %+v", out)
	}
	if len(out) > 4 {
		t.Fatalf("shortlist kept %d", len(out))
	}
}

func TestClipRuneSafe(t *testing.T) {
	s := clip("héllo", 2)
	if s != "h" {
		t.Fatalf("clip = %q", s)
	}
}
