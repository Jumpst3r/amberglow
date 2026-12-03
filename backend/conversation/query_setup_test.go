package conversation

import "testing"

func TestParseContextualizeRewrite(t *testing.T) {
	standalone, queries, err := parseContextualizeRewrite("```json\n" + `{"standalone_question":" How does BERT mask tokens? ","search_queries":["BERT masking"," ","MLM objective","a","b"]}` + "\n```")
	if err != nil {
		t.Fatal(err)
	}
	if standalone != "How does BERT mask tokens?" {
		t.Errorf("standalone = %q", standalone)
	}
	if len(queries) != numQueryVariants || queries[0] != "BERT masking" || queries[1] != "MLM objective" {
		t.Errorf("queries = %q, want %d non-blank variants in order", queries, numQueryVariants)
	}

	if _, q, err := parseContextualizeRewrite(`{"standalone_question":"Why?","search_queries":[]}`); err != nil || len(q) != 1 || q[0] != "Why?" {
		t.Errorf("no variants: queries = %q, err = %v; want the standalone question", q, err)
	}
	if _, _, err := parseContextualizeRewrite(`{"standalone_question":"  ","search_queries":["x"]}`); err == nil {
		t.Error("blank standalone question should be an error")
	}
	if _, _, err := parseContextualizeRewrite(`not json`); err == nil {
		t.Error("invalid JSON should be an error")
	}
}
