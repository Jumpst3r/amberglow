package libraryassistant

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/Jumpst3r/amberglow/backend/db"
)

func papers(titles ...string) []db.Document {
	docs := make([]db.Document, 0, len(titles))
	for i, title := range titles {
		docs = append(docs, db.Document{ID: "doc-" + paperRef(i), Description: title, UpdatedAt: time.Now()})
	}
	return docs
}

func groupPaths(plan organizePlanResponse) []string {
	out := make([]string, 0, len(plan.Groups))
	for _, group := range plan.Groups {
		out = append(out, group.Collection)
	}
	return out
}

func TestPlanPromptIncludesGeneratedPaperOverviews(t *testing.T) {
	prompt, err := planPrompt(
		[]db.Document{{ID: "paper-1", Description: "A paper", Authors: "Ada"}},
		planRules{},
		map[string]db.DocumentOverview{"paper-1": {Summary: "An AI-generated overview."}},
		"",
	)
	if err != nil {
		t.Fatalf("planPrompt: %v", err)
	}
	var payload struct {
		Papers []struct {
			Ref      string `json:"ref"`
			Overview string `json:"overview"`
		} `json:"papers"`
	}
	if err := json.Unmarshal([]byte(prompt), &payload); err != nil {
		t.Fatalf("unmarshal prompt: %v", err)
	}
	if len(payload.Papers) != 1 || payload.Papers[0].Overview != "An AI-generated overview." {
		t.Fatalf("overview = %#v", payload.Papers)
	}
	// The model never sees a document ID, only a position in this plan.
	if payload.Papers[0].Ref != "p1" || strings.Contains(prompt, "paper-1") {
		t.Fatalf("prompt = %s, want the paper named by ref only", prompt)
	}
}

func TestPlanPromptDescribesExistingCollectionsByWhatTheyHold(t *testing.T) {
	rules := planRules{Existing: []existingCollection{
		{Path: "Security", Papers: 12, Examples: []string{"A", "B", "C", "D"}},
	}}
	prompt, err := planPrompt(papers("One"), rules, nil, "")
	if err != nil {
		t.Fatalf("planPrompt: %v", err)
	}
	var payload struct {
		Existing []struct {
			Path     string   `json:"path"`
			Papers   int      `json:"papers"`
			Examples []string `json:"examples"`
		} `json:"existing_collections"`
	}
	if err := json.Unmarshal([]byte(prompt), &payload); err != nil {
		t.Fatalf("unmarshal prompt: %v", err)
	}
	if len(payload.Existing) != 1 || payload.Existing[0].Papers != 12 || len(payload.Existing[0].Examples) != 4 {
		t.Fatalf("existing_collections = %#v", payload.Existing)
	}
}

func TestPlanPromptOffersOnlyDirectChildrenWhenSubdividing(t *testing.T) {
	rules := planRules{ParentPath: "Thesis", Existing: []existingCollection{
		{Path: "Security"}, {Path: "Thesis"}, {Path: "Thesis/PSI"}, {Path: "Thesis/PSI/Deep"},
	}}
	prompt, err := planPrompt(papers("One"), rules, nil, "")
	if err != nil {
		t.Fatalf("planPrompt: %v", err)
	}
	var payload struct {
		Parent   string `json:"parent_collection"`
		Existing []struct {
			Path string `json:"path"`
		} `json:"existing_subcollections"`
		All []any `json:"existing_collections"`
	}
	if err := json.Unmarshal([]byte(prompt), &payload); err != nil {
		t.Fatalf("unmarshal prompt: %v", err)
	}
	if payload.Parent != "Thesis" || len(payload.Existing) != 1 || payload.Existing[0].Path != "Thesis/PSI" || len(payload.All) != 0 {
		t.Fatalf("payload = %#v", payload)
	}
}

func TestSystemPromptMatchesTheJob(t *testing.T) {
	filing := systemPromptFor(planRules{})
	if !strings.Contains(filing, "You file papers") || strings.Contains(filing, "existing collections only") {
		t.Fatalf("filing prompt = %q", filing)
	}
	subdividing := systemPromptFor(planRules{ParentPath: "Thesis", ExistingOnly: true})
	if !strings.Contains(subdividing, "You subdivide one collection") || !strings.Contains(subdividing, "existing sub-collections only") {
		t.Fatalf("subdividing prompt = %q", subdividing)
	}
}

func TestNormalizeModelPlanKeepsOnlyKnownPapersOnce(t *testing.T) {
	plan, err := normalizeModelPlan(`{
		"summary":"A small structure",
		"groups":[
			{"collection":"Security/PSI","rationale":"topic","papers":["p1","p9","p1"]},
			{"collection":"Security","rationale":"duplicate is ignored","papers":["p1","p2"]}
		]
	}`, papers("Paper A", "Paper B"), planRules{})
	if err != nil {
		t.Fatalf("normalizeModelPlan: %v", err)
	}
	if len(plan.Groups) != 2 || len(plan.Groups[0].Documents) != 1 || plan.Groups[0].Documents[0].ID != "doc-p1" {
		t.Fatalf("first group = %#v", plan.Groups)
	}
	if len(plan.Groups[1].Documents) != 1 || plan.Groups[1].Documents[0].ID != "doc-p2" {
		t.Fatalf("second group = %#v", plan.Groups)
	}
}

func TestNormalizeModelPlanLeavesPapersUnplacedRatherThanFailing(t *testing.T) {
	plan, err := normalizeModelPlan(`{
		"summary":"",
		"groups":[{"collection":"__reserved","rationale":"","papers":["p1"]}]
	}`, papers("Paper"), planRules{})
	if err != nil {
		t.Fatalf("normalizeModelPlan: %v", err)
	}
	if len(plan.Groups) != 0 || len(plan.Unplaced) != 1 || plan.Unplaced[0].ID != "doc-p1" || plan.Summary == "" {
		t.Fatalf("plan = %#v, want an empty plan that still lists the paper", plan)
	}
}

func TestNormalizeModelPlanScopedCollectionOnlyAllowsDirectChildren(t *testing.T) {
	plan, err := normalizeModelPlan(`{
		"summary":"scoped",
		"groups":[
			{"collection":"Other/Topic","rationale":"not in parent","papers":["p1"]},
			{"collection":"Thesis/PSI/Deep","rationale":"too deep","papers":["p2"]},
			{"collection":"Thesis/PSI","rationale":"valid","papers":["p3"]}
		]
	}`, papers("Outside", "Deep", "Inside"), planRules{ParentPath: "Thesis"})
	if err != nil {
		t.Fatalf("normalizeModelPlan: %v", err)
	}
	if got := groupPaths(plan); len(got) != 1 || got[0] != "Thesis/PSI" || plan.Groups[0].Documents[0].ID != "doc-p3" {
		t.Fatalf("groups = %#v", plan.Groups)
	}
	if len(plan.Unplaced) != 2 {
		t.Fatalf("unplaced = %#v, want the two refused papers", plan.Unplaced)
	}
}

func TestNormalizeModelPlanPrefersTheExistingCollectionAndItsSpelling(t *testing.T) {
	rules := planRules{Existing: []existingCollection{{Path: "Machine Learning", Papers: 24}}}
	plan, err := normalizeModelPlan(`{
		"summary":"",
		"groups":[
			{"collection":"Quantum Sensing","rationale":"new","papers":["p1","p2"]},
			{"collection":"machine learning","rationale":"fits","papers":["p3"]},
			{"collection":" Machine Learning ","rationale":"same place","papers":["p4"]}
		]
	}`, papers("Q1", "Q2", "ML1", "ML2"), rules)
	if err != nil {
		t.Fatalf("normalizeModelPlan: %v", err)
	}
	// One destination for the existing collection, in the reader's spelling,
	// and listed ahead of the new one although the model put it second.
	if got := groupPaths(plan); len(got) != 2 || got[0] != "Machine Learning" || got[1] != "Quantum Sensing" {
		t.Fatalf("groups = %v", got)
	}
	first := plan.Groups[0]
	if !first.Existing || first.ExistingCount != 24 || len(first.Documents) != 2 || plan.Groups[1].Existing {
		t.Fatalf("groups = %#v", plan.Groups)
	}
	if plan.Summary != "Files 2 papers into 1 existing collection and 2 papers into 1 new collection." {
		t.Fatalf("summary = %q", plan.Summary)
	}
}

func TestNormalizeModelPlanRefusesANewCollectionForOnePaper(t *testing.T) {
	rules := planRules{Existing: []existingCollection{{Path: "Security"}}}
	plan, err := normalizeModelPlan(`{
		"summary":"",
		"groups":[
			{"collection":"Lonely Topic","rationale":"one","papers":["p1"]},
			{"collection":"Security","rationale":"one, but it exists","papers":["p2"]},
			{"collection":"Shared Topic","rationale":"two","papers":["p3","p4"]}
		]
	}`, papers("A", "B", "C", "D"), rules)
	if err != nil {
		t.Fatalf("normalizeModelPlan: %v", err)
	}
	if got := groupPaths(plan); len(got) != 2 || got[0] != "Security" || got[1] != "Shared Topic" {
		t.Fatalf("groups = %v", got)
	}
	if len(plan.Unplaced) != 1 || plan.Unplaced[0].ID != "doc-p1" {
		t.Fatalf("unplaced = %#v", plan.Unplaced)
	}
}

func TestNormalizeModelPlanAllowsASingletonWhenTheJobIsTiny(t *testing.T) {
	plan, err := normalizeModelPlan(`{
		"summary":"",
		"groups":[{"collection":"New Topic","rationale":"one","papers":["p1"]}]
	}`, papers("Only one selected"), planRules{})
	if err != nil {
		t.Fatalf("normalizeModelPlan: %v", err)
	}
	if len(plan.Groups) != 1 {
		t.Fatalf("groups = %#v, want the single proposal kept", plan.Groups)
	}
}

func TestNormalizeModelPlanExistingOnlyDropsNewCollections(t *testing.T) {
	rules := planRules{ExistingOnly: true, Existing: []existingCollection{{Path: "Security"}}}
	plan, err := normalizeModelPlan(`{
		"summary":"",
		"groups":[
			{"collection":"Brand New","rationale":"","papers":["p1","p2"]},
			{"collection":"Security","rationale":"","papers":["p3"]}
		]
	}`, papers("A", "B", "C", "D"), rules)
	if err != nil {
		t.Fatalf("normalizeModelPlan: %v", err)
	}
	if got := groupPaths(plan); len(got) != 1 || got[0] != "Security" || len(plan.Unplaced) != 3 {
		t.Fatalf("groups = %v, unplaced = %d", got, len(plan.Unplaced))
	}
}

func TestNormalizeModelPlanDoesNotCallARenameASplit(t *testing.T) {
	plan, err := normalizeModelPlan(`{
		"summary":"Everything here is about one thing.",
		"groups":[{"collection":"Thesis/Everything","rationale":"","papers":["p1","p2","p3","p4","p5"]}]
	}`, papers("A", "B", "C", "D", "E"), planRules{ParentPath: "Thesis"})
	if err != nil {
		t.Fatalf("normalizeModelPlan: %v", err)
	}
	if len(plan.Groups) != 0 || len(plan.Unplaced) != 5 || plan.Summary != "Everything here is about one thing." {
		t.Fatalf("plan = %#v", plan)
	}
}

func TestPlanPromptCarriesTheReadersHint(t *testing.T) {
	prompt, err := planPrompt(papers("A paper"), planRules{}, nil, "group by method, not topic")
	if err != nil {
		t.Fatalf("planPrompt: %v", err)
	}
	var payload struct {
		UserHint string `json:"user_hint"`
	}
	if err := json.Unmarshal([]byte(prompt), &payload); err != nil {
		t.Fatalf("unmarshal prompt: %v", err)
	}
	if payload.UserHint != "group by method, not topic" {
		t.Fatalf("user_hint = %q", payload.UserHint)
	}
}

func TestClipCutsOnARuneBoundary(t *testing.T) {
	if got := clip("  héllo wörld  ", 2); got != "h" {
		t.Fatalf("clip = %q", got)
	}
}

func TestPlanSnapshotsEveryCandidateNotOnlyThePlacedOnes(t *testing.T) {
	docs := []db.Document{
		{ID: "a", Description: "Placed by the model", UpdatedAt: time.Now()},
		{ID: "b", Description: "Left out of every group", UpdatedAt: time.Now()},
	}
	response := organizePlanResponse{Groups: []planGroup{{
		Collection: "Security", Documents: []planDocument{{ID: "a"}},
	}}}
	plan := newOrganizationPlan("reader@example.com", "", response, docs)
	// A reader can drag an unplaced paper into a group during review, so the
	// plan has to authorize it too.
	if _, ok := plan.Snapshots["b"]; !ok {
		t.Fatalf("snapshots = %#v, want the unplaced paper included", plan.Snapshots)
	}
	if _, ok := plan.Assignments["b"]; ok {
		t.Fatalf("assignments = %#v, want only what the model placed", plan.Assignments)
	}
	if plan.ExpiresAt.Before(time.Now()) {
		t.Fatalf("expires at %v, want a future review window", plan.ExpiresAt)
	}
}

func TestUnfiledReadsTheMembershipSetNotTheLegacyField(t *testing.T) {
	cases := []struct {
		name string
		doc  db.Document
		want bool
	}{
		{"in nothing", db.Document{Collections: []string{}}, true},
		{"legacy field empty but filed", db.Document{Collection: "", Collections: []string{"test"}}, false},
		{"filed through the legacy field only", db.Document{Collection: "Thesis", Collections: []string{}}, false},
		{"filed both ways", db.Document{Collection: "Thesis", Collections: []string{"Thesis"}}, false},
	}
	for _, c := range cases {
		if got := unfiled(c.doc); got != c.want {
			t.Errorf("%s: unfiled = %v, want %v", c.name, got, c.want)
		}
	}
}
