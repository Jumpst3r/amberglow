package refimport

import (
	"os"
	"path/filepath"
	"testing"
)

func TestResolveAttachmentFindsNestedFilesFromOneWalk(t *testing.T) {
	root := t.TempDir()
	write := func(rel string) string {
		t.Helper()
		p := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("%PDF-1.4"), 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}
	direct := write("a/direct.pdf")
	nested := write("x/y/Paper One.PDF")
	write("z/paper one.pdf") // the same name again, later in walk order
	t.Cleanup(func() { forgetAttachments(root) })

	if got := resolveAttachment(root, "a/direct.pdf"); got != direct {
		t.Fatalf("path as given: got %q, want %q", got, direct)
	}
	// Mendeley-style absolute path: only the name matches, in any case, and
	// the first match in walk order wins.
	if got := resolveAttachment(root, "/home/someone/Papers/paper one.pdf"); got != nested {
		t.Fatalf("by name: got %q, want %q", got, nested)
	}
	if got := resolveAttachment(root, "/home/someone/missing.pdf"); got != "" {
		t.Fatalf("missing file resolved to %q", got)
	}

	// The archive is walked once: a file that appears after the first
	// lookup by name is not seen until the index is dropped.
	late := write("late/late.pdf")
	if got := resolveAttachment(root, "/elsewhere/late.pdf"); got != "" {
		t.Fatalf("archive walked again: found %q", got)
	}
	forgetAttachments(root)
	if got := resolveAttachment(root, "/elsewhere/late.pdf"); got != late {
		t.Fatalf("after forgetAttachments: got %q, want %q", got, late)
	}
}
