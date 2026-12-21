package conversation

import (
	"reflect"
	"testing"
)

func TestSalientTerms(t *testing.T) {
	for q, want := range map[string][]string{
		"Which papers in my library attack Intel TDX?":                       {"Intel", "TDX"},
		"What has Shweta Shinde published on attacking confidential VMs?":    {"Shweta", "Shinde", "VMs"},
		"Which rollback protection papers from 2024 onwards avoid counters?": nil,
		"Attacks on ARMv9 realms":                                            {"ARMv9"},
		"Papers on SEV-SNP and sev-snp interrupts":                           {"SEV-SNP"},
		"which papers discuss enclaves?":                                     nil,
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
