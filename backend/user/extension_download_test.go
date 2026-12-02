package user

import "testing"

func TestSkipInExtensionZip(t *testing.T) {
	cases := []struct {
		rel   string
		isDir bool
		skip  bool
	}{
		{"store-assets", true, true},
		{"tools", true, true},
		{"dist", true, true},
		{"icons", true, false},
		{"STORE.md", false, true},
		{".gitignore", false, true},
		{"collection-colors.test.mjs", false, true},
		{"README.md", false, false},
		{"manifest.json", false, false},
		{"background.js", false, false},
		{"icons/icon128.png", false, false},
	}
	for _, c := range cases {
		if got := skipInExtensionZip(c.rel, c.isDir); got != c.skip {
			t.Errorf("skipInExtensionZip(%q, %v) = %v, want %v", c.rel, c.isDir, got, c.skip)
		}
	}
}
