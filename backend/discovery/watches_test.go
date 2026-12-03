package discovery

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/Jumpst3r/amberglow/backend/db"
)

// TestWatchSuggestionSchemaIsStrict pins the suggestion schema: strict JSON,
// one array of strings, nothing else.
func TestWatchSuggestionSchemaIsStrict(t *testing.T) {
	var s struct {
		JSONSchema struct {
			Strict bool `json:"strict"`
			Schema struct {
				AdditionalProperties bool                       `json:"additionalProperties"`
				Required             []string                   `json:"required"`
				Properties           map[string]json.RawMessage `json:"properties"`
			} `json:"schema"`
		} `json:"json_schema"`
	}
	if err := json.Unmarshal(watchSuggestionSchema, &s); err != nil {
		t.Fatal(err)
	}
	if !s.JSONSchema.Strict || s.JSONSchema.Schema.AdditionalProperties || len(s.JSONSchema.Schema.Properties) != 1 ||
		strings.Join(s.JSONSchema.Schema.Required, ",") != "queries" {
		t.Errorf("schema = %+v", s)
	}
}

func TestParseWatchSuggestions(t *testing.T) {
	got, err := ParseWatchSuggestions(`{"queries":["  \"open-vocabulary  3D segmentation\" ","Open-vocabulary 3D segmentation","ab","scene graphs","point cloud grounding","one too many"]}`)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(got, "|") != "open-vocabulary 3D segmentation|scene graphs|point cloud grounding" {
		t.Errorf("got %q", got)
	}
	if _, err := ParseWatchSuggestions("not json"); err == nil {
		t.Error("junk parsed")
	}
	if CleanWatchQuery(strings.Repeat("x", WatchQueryMax+1)) != "" {
		t.Error("an over-long query was kept")
	}
}

func TestWatchSuggestionInputNeedsPapers(t *testing.T) {
	if watchSuggestionInput(Profile{Collection: "Empty"}) != "" {
		t.Error("an empty collection produced a prompt")
	}
	in := watchSuggestionInput(Profile{Collection: "3D", KeyPapers: []ProfilePaper{{Title: "OpenScene", Abstract: "We..."}}, TopTitles: []string{"OpenScene", "LERF"}})
	if !strings.Contains(in, "OpenScene") || strings.Count(in, "OpenScene") != 1 || !strings.Contains(in, "LERF") {
		t.Errorf("prompt = %q", in)
	}
}

// TestWatchLaneScoring pins the watch lane: a top match scores below a paper
// citing the collection, its signal quotes the query, and a paper several
// lanes found keeps the queries it matched.
func TestWatchLaneScoring(t *testing.T) {
	w := db.DiscoveryCandidate{DOI: "10.1/w", Title: "W", PubYear: "2026", Lane: db.LaneWatch, Lanes: []string{db.LaneWatch},
		Strength: 100, Watches: []string{"scene graphs"}, CitedBy: -1}
	cite := candidate("10.1/c", 1, "2026")
	items := byDOI(Rank([]db.DiscoveryCandidate{w, cite}, Options{Now: testNow}))
	if items["10.1/w"].Score >= items["10.1/c"].Score {
		t.Errorf("a watch match (%v) outranked a citing paper (%v)", items["10.1/w"].Score, items["10.1/c"].Score)
	}
	if !strings.Contains(strings.Join(items["10.1/w"].Signals, "|"), "Matches your watch “scene graphs”") {
		t.Errorf("signals = %v", items["10.1/w"].Signals)
	}

	both := cite
	both.DOI = "10.1/W"
	merged := MergeLanes([]db.DiscoveryCandidate{both}, []db.DiscoveryCandidate{w})
	if len(merged) != 1 || merged[0].Lane != db.LaneCites || strings.Join(merged[0].Watches, ",") != "scene graphs" {
		t.Errorf("merged = %+v", merged)
	}
	if !strings.Contains(laneLine(Item{DiscoveryCandidate: w}), "topic watch “scene graphs”") {
		t.Error("the prompt does not name the watch")
	}
}
