package openalex

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestImpactByDOIsBatchesAndParses(t *testing.T) {
	var calls atomic.Int32
	var gotSelect string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		gotSelect = r.URL.Query().Get("select")
		filter := strings.TrimPrefix(r.URL.Query().Get("filter"), "doi:")
		var results []map[string]any
		for i, d := range strings.Split(filter, "|") {
			src := map[string]any{"display_name": "Venue", "type": "journal"}
			if i == 0 {
				src["type"] = "repository"
			}
			results = append(results, map[string]any{
				"doi":              "https://doi.org/" + d,
				"cited_by_count":   i,
				"primary_location": map[string]any{"source": src},
			})
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"results": results})
	}))
	defer srv.Close()
	baseURL = srv.URL

	dois := make([]string, 0, 120)
	for i := 0; i < 120; i++ {
		dois = append(dois, "10.1000/p"+strings.Repeat("x", i%7)+string(rune('a'+i%26))+string(rune('a'+i/26)))
	}
	dois = append(dois, "not-a-doi", strings.ToUpper(dois[0]))

	got, err := newTestClient(srv).ImpactByDOIs(context.Background(), dois)
	if err != nil {
		t.Fatal(err)
	}
	// 120 distinct valid DOIs at 50 per request is 3 requests.
	if n := calls.Load(); n != 3 {
		t.Errorf("requests = %d, want 3", n)
	}
	if gotSelect != impactSelectFields {
		t.Errorf("select = %q, want the lean impact projection", gotSelect)
	}
	if len(got) != 120 {
		t.Fatalf("got %d results, want 120", len(got))
	}
	first := got[strings.ToLower(dois[0])]
	if first.VenueType != "repository" || first.CitedByCount != 0 {
		t.Errorf("first = %+v", first)
	}
	second := got[strings.ToLower(dois[1])]
	if second.VenueType != "journal" || second.CitedByCount != 1 {
		t.Errorf("second = %+v", second)
	}
}

func TestToWorkRefCitedByIsOptional(t *testing.T) {
	var withCount, without rawCitingWork
	if err := json.Unmarshal([]byte(`{"doi":"https://doi.org/10.1/a","cited_by_count":0,
		"primary_location":{"source":{"display_name":"CVPR","type":"conference"}}}`), &withCount); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(`{"doi":"https://doi.org/10.1/b"}`), &without); err != nil {
		t.Fatal(err)
	}
	a, b := withCount.toWorkRef(), without.toWorkRef()
	if !a.HasCitedBy || a.CitedByCount != 0 || a.VenueType != "conference" {
		t.Errorf("with count: %+v (a genuine 0 must stay known)", a)
	}
	if b.HasCitedBy {
		t.Errorf("without count: %+v, want unknown", b)
	}
}
