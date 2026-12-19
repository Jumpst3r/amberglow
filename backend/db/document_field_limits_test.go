package db

import (
	"strings"
	"testing"
)

func TestTooLongDocumentField(t *testing.T) {
	if k := TooLongDocumentField(map[string]string{"venue": "CCS '22", "authors": strings.Repeat("Ann Lee and ", 3000)}); k != "" {
		t.Errorf("real values refused: %q", k)
	}
	if k := TooLongDocumentField(map[string]string{"description": "A title", "venue": strings.Repeat("A&", 1000)}); k != "venue" {
		t.Errorf("an overlong venue gave %q, want venue", k)
	}
	if k := TooLongDocumentField(map[string]string{"unknown_field": strings.Repeat("x", 1<<20)}); k != "" {
		t.Errorf("an unknown field, which the writer ignores, gave %q", k)
	}
	if !CreatorsFit([]Creator{{Family: "Lee", Given: "Ann"}}) {
		t.Error("a one-person creator list refused")
	}
	if CreatorsFit([]Creator{{Literal: strings.Repeat("x", 2000)}}) {
		t.Error("an overlong creator name accepted")
	}
}
