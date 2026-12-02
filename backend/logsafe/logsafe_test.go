package logsafe

import (
	"strings"
	"testing"
)

func TestURLDropsEverythingButSchemeAndHost(t *testing.T) {
	cases := []string{
		"https://user:pw@papers.example.edu/secure/doc-4471.pdf?token=abcdef&sig=zz#page=3",
		"https://SCHOLAR.example.com/search?q=private+search+terms",
	}
	secrets := []string{"user", "pw", "token", "abcdef", "sig", "doc-4471", "private", "page=3"}
	for _, raw := range cases {
		got := URL(raw)
		for _, s := range secrets {
			if strings.Contains(got, s) {
				t.Errorf("URL(%q) = %q, leaked %q", raw, got, s)
			}
		}
		if strings.ContainsAny(got, "?&") {
			t.Errorf("URL(%q) = %q, kept query syntax", raw, got)
		}
	}
	if got, want := URL("https://arxiv.org/abs/2409.19091?x=1"), "https://arxiv.org#"; !strings.HasPrefix(got, want) {
		t.Errorf("URL() = %q, want prefix %q", got, want)
	}
}

func TestURLIsStableAndDistinguishing(t *testing.T) {
	a := URL("https://arxiv.org/abs/1")
	if a != URL("https://arxiv.org/abs/1") {
		t.Error("URL() is not stable for the same input")
	}
	if a == URL("https://arxiv.org/abs/2") {
		t.Error("URL() collides across different paths on the same host")
	}
}

func TestURLEdgeCases(t *testing.T) {
	if got := URL(""); got != "-" {
		t.Errorf("URL(\"\") = %q, want %q", got, "-")
	}
	if got := URL("not a url"); !strings.HasPrefix(got, "(unparsed)#") {
		t.Errorf("URL(\"not a url\") = %q, want an unparsed reference", got)
	}
	if got := Host("https://Example.COM/a"); got != "example.com" {
		t.Errorf("Host() = %q, want %q", got, "example.com")
	}
}

func TestUserIsStableCaseInsensitiveAndOpaque(t *testing.T) {
	a := User("Someone@Example.org")
	b := User(" someone@example.org ")
	if a != b {
		t.Fatalf("User should fold case and space: %q vs %q", a, b)
	}
	if !strings.HasPrefix(a, "u#") || strings.Contains(a, "example") {
		t.Fatalf("User leaked the key: %q", a)
	}
	if User("") != "-" {
		t.Fatalf("empty key = %q", User(""))
	}
}
