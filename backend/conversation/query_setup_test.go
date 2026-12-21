package conversation

import (
	"reflect"
	"testing"
)

func TestParseQueryPlanFirstQuestion(t *testing.T) {
	raw := "```json\n" + `{"standalone_question":" How does BERT mask tokens? ","follow_up":"drill_down","intent":"lookup",` +
		`"search_queries":["BERT masking"," ","MLM objective","bert masking","a","b"],"compare_targets":["x","y"],` +
		`"authors":[],"year_from":0,"year_to":0}` + "\n```"
	plan, err := parseQueryPlan(raw, "how does bert mask tokens", false)
	if err != nil {
		t.Fatal(err)
	}
	if plan.searchQuery != "how does bert mask tokens" || plan.standalone != "" {
		t.Errorf("a first question is searched as asked: searchQuery=%q standalone=%q", plan.searchQuery, plan.standalone)
	}
	if plan.followUp != followUpNone {
		t.Errorf("a first question has no follow-up kind, got %q", plan.followUp)
	}
	want := []string{"how does bert mask tokens", "BERT masking", "MLM objective", "a"}
	if !reflect.DeepEqual(plan.queries, want) {
		t.Errorf("queries = %q, want %q (the question, then the variants trimmed, deduplicated, %d at most)", plan.queries, want, numQueryVariants)
	}
	if plan.compareTargets != nil {
		t.Errorf("compare targets kept for a lookup: %q", plan.compareTargets)
	}
	if !plan.filter.empty() {
		t.Errorf("no filter stated, got %+v", plan.filter)
	}
}

func TestParseQueryPlanFollowUp(t *testing.T) {
	raw := `{"standalone_question":"Which dataset did Devlin et al. use to pre-train BERT?","follow_up":"drill_down","intent":"lookup",` +
		`"search_queries":["BERT pre-training corpus"],"compare_targets":[],"authors":["Devlin"],"year_from":0,"year_to":0}`
	plan, err := parseQueryPlan(raw, "what data did they use?", true)
	if err != nil {
		t.Fatal(err)
	}
	if plan.searchQuery != "Which dataset did Devlin et al. use to pre-train BERT?" || plan.standalone != plan.searchQuery {
		t.Errorf("a follow-up is searched in its standalone form: %+v", plan)
	}
	if plan.followUp != followUpDrillDown {
		t.Errorf("followUp = %q", plan.followUp)
	}
	if !reflect.DeepEqual(plan.filter.Authors, []string{"Devlin"}) {
		t.Errorf("authors = %q", plan.filter.Authors)
	}

	if _, err := parseQueryPlan(`{"standalone_question":"  ","follow_up":"elaborate","intent":"lookup","search_queries":["x"],"compare_targets":[],"authors":[],"year_from":0,"year_to":0}`, "why?", true); err == nil {
		t.Error("a follow-up without a standalone question should be an error")
	}
	if _, err := parseQueryPlan(`not json`, "q", false); err == nil {
		t.Error("invalid JSON should be an error")
	}
}

func TestParseQueryPlanLabelsAndBounds(t *testing.T) {
	raw := `{"standalone_question":"Compare LoRA and adapters","follow_up":"sideways","intent":"compare",` +
		`"search_queries":[],"compare_targets":["LoRA parameter efficiency","adapter layers parameter efficiency","prefix tuning","p-tuning","IA3"],` +
		`"authors":["Hu","X",""],"year_from":2023,"year_to":2019}`
	plan, err := parseQueryPlan(raw, "and vs adapters?", true)
	if err != nil {
		t.Fatal(err)
	}
	if plan.followUp != followUpElaborate {
		t.Errorf("an unknown follow-up label must read as elaborate, got %q", plan.followUp)
	}
	if plan.intent != intentCompare || len(plan.compareTargets) != maxCompareTargets {
		t.Errorf("compare targets = %q, want %d", plan.compareTargets, maxCompareTargets)
	}
	if !reflect.DeepEqual(plan.queries, []string{"Compare LoRA and adapters"}) {
		t.Errorf("no variants must fall back to the standalone question, got %q", plan.queries)
	}
	if !reflect.DeepEqual(plan.filter.Authors, []string{"Hu", "X"}) {
		t.Errorf("authors = %q", plan.filter.Authors)
	}
	if plan.filter.YearFrom != 2019 || plan.filter.YearTo != 2023 {
		t.Errorf("reversed years must be swapped, got %d-%d", plan.filter.YearFrom, plan.filter.YearTo)
	}

	one := `{"standalone_question":"q","follow_up":"none","intent":"compare","search_queries":["q"],"compare_targets":["only one"],"authors":[],"year_from":3000,"year_to":-1}`
	plan, err = parseQueryPlan(one, "q", false)
	if err != nil {
		t.Fatal(err)
	}
	if plan.compareTargets != nil {
		t.Errorf("a single compare target is no comparison to split, got %q", plan.compareTargets)
	}
	if !plan.filter.empty() {
		t.Errorf("implausible years must be dropped, got %+v", plan.filter)
	}

	unknown := `{"standalone_question":"q","follow_up":"none","intent":"poem","search_queries":["q"],"compare_targets":[],"authors":[],"year_from":0,"year_to":0}`
	if plan, err = parseQueryPlan(unknown, "q", false); err != nil || plan.intent != intentLookup {
		t.Errorf("an unknown intent must read as lookup, got %q (err %v)", plan.intent, err)
	}
}
