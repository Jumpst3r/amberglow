package conversation

import (
	"reflect"
	"testing"
)

func TestSalientTerms(t *testing.T) {
	for q, want := range map[string][]string{
		"Which papers in my library fine-tune BERT on SQuAD?":     {"BERT", "SQuAD"},
		"What has Leslie Lamport published on consensus in RPCs?": {"Leslie", "Lamport", "RPCs"},
		"Which papers from 2024 onwards avoid locking?":           nil,
		"Attacks on ARMv9 realms":                                 {"ARMv9"},
		"Papers on RISC-V and risc-v interrupts":                  {"RISC-V"},
		"which papers discuss consensus?":                         nil,
	} {
		if got := salientTerms(q); !reflect.DeepEqual(got, want) {
			t.Errorf("salientTerms(%q) = %q, want %q", q, got, want)
		}
	}
}

func TestMergeIDs(t *testing.T) {
	if got := mergeIDs([]string{"a", "b"}, []string{"b", "c", "c"}); !reflect.DeepEqual(got, []string{"a", "b", "c"}) {
		t.Errorf("mergeIDs = %q", got)
	}
}
