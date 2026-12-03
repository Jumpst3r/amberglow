package crossref

import "testing"

func TestParseWorkUpdates(t *testing.T) {
	body := []byte(`{"status":"ok","message":{"DOI":"10.1016/s0140-6736(20)31180-6","updated-by":[
		{"updated":{"date-parts":[[2020,6,4]]},"DOI":"10.1016/S0140-6736(20)31324-6","type":"retraction","source":"publisher","label":"Retraction"},
		{"updated":{"date-parts":[[2020,6,4]]},"DOI":"10.1016/s0140-6736(20)31324-6","type":"retraction","source":"retraction-watch","label":"Retraction"},
		{"updated":{"date-parts":[[2020,6,3]]},"DOI":"10.1016/s0140-6736(20)31290-3","type":"expression_of_concern","source":"publisher"},
		{"updated":{"date-parts":[[2020,5,30]]},"DOI":"10.1016/s0140-6736(20)31000-x","type":"correction","source":"publisher"}
	]}}`)
	got, err := parseWorkUpdates(body)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("got %d updates %+v, want the retraction once and the expression of concern (corrections dropped)", len(got), got)
	}
	best := MostSevereUpdate(got)
	if best == nil || best.Type != UpdateRetraction || best.Date != "2020-06-04" || best.NoticeDOI != "10.1016/s0140-6736(20)31324-6" || best.Source != "publisher" {
		t.Errorf("most severe = %+v, want the June 2020 retraction", best)
	}
}

func TestParseWorkUpdates_None(t *testing.T) {
	got, err := parseWorkUpdates([]byte(`{"message":{"DOI":"10.1/x"}}`))
	if err != nil || got != nil {
		t.Fatalf("got %+v, %v; want nothing", got, err)
	}
	if MostSevereUpdate(got) != nil {
		t.Error("MostSevereUpdate of nothing should be nil")
	}
}

func TestNormalizeUpdateType(t *testing.T) {
	for in, want := range map[string]string{
		"Retraction":            UpdateRetraction,
		"expression-of-concern": UpdateExpressionOfConcern,
		"Partial Retraction":    UpdatePartialRetraction,
		"withdrawn":             UpdateWithdrawal,
	} {
		if got := normalizeUpdateType(in); got != want {
			t.Errorf("normalizeUpdateType(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestFormatDateParts(t *testing.T) {
	cases := map[string][][]int{
		"2021-03-09": {{2021, 3, 9}},
		"2021-03":    {{2021, 3}},
		"2021":       {{2021}},
		"":           {},
	}
	for want, in := range cases {
		if got := formatDateParts(in); got != want {
			t.Errorf("formatDateParts(%v) = %q, want %q", in, got, want)
		}
	}
}
