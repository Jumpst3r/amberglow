package email

import (
	"strings"
	"testing"
)

func TestInertNameDefusesWhatMailClientsLink(t *testing.T) {
	cases := map[string]string{
		"Ada Lovelace":                    "Ada Lovelace",
		"re-verify at evil.example":       "re-verify at evil\u2024example",
		"https://evil.example/login":      "https\uA789//evil\u2024example/login",
		"admin@evil.example":              "admin\uFE6Bevil\u2024example",
		"\u202eevil\u200b name\r\nBcc: x": "evil nameBcc\uA789 x",
		"   ":                             "someone",
	}
	for in, want := range cases {
		if got := inertName(in); got != want {
			t.Errorf("inertName(%q) = %q, want %q", in, got, want)
		}
	}
	long := strings.Repeat("a", 200)
	if got := []rune(inertName(long)); len(got) != maxNameRunes+1 || got[len(got)-1] != '\u2026' {
		t.Errorf("a long name is %d runes, want %d ending in an ellipsis", len(got), maxNameRunes+1)
	}
}
