package zotero

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Jumpst3r/amberglow/backend/websnapshot"
)

// A file the RDF points at but the archive left out is reported alongside the
// attachments listed with no path at all; one that is present is not.
func TestMissingFilesChecksTheArchive(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "files", "1"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "files", "1", "here.pdf"), []byte("%PDF-1.4"), 0o644); err != nil {
		t.Fatal(err)
	}
	it := Item{
		AttachmentPaths: []string{"files/1/here.pdf", "files/2/gone.pdf", "../escape.pdf"},
		MissingFiles:    []MissingFile{{Title: "Full Text PDF"}, {Title: "Snapshot", Snapshot: true}},
	}
	got := strings.Join(missingFiles(root, it), "|")
	if got != "Full Text PDF|gone.pdf|escape.pdf" {
		t.Errorf("missing: %q", got)
	}
}

// A web page's snapshot counts when it is missing; a paper's does not, since
// it would not have been used.
func TestMissingSnapshotsOnlyForWebItems(t *testing.T) {
	root := t.TempDir()
	web := Item{ItemType: "webpage", Snapshots: []Snapshot{{Path: "files/9/page.html"}}, MissingFiles: []MissingFile{{Title: "Snapshot", Snapshot: true}}}
	if got := strings.Join(missingFiles(root, web), "|"); got != "Snapshot|page.html" {
		t.Errorf("web page: %q", got)
	}
	paper := web
	paper.ItemType = "journalArticle"
	if got := missingFiles(root, paper); len(got) != 0 {
		t.Errorf("paper: %q", got)
	}
}

func TestResolveSnapshotStaysInsideTheExport(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "files", "1"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "files", "1", "page.html"), []byte("<p>x</p>"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("/etc/hostname", filepath.Join(root, "files", "1", "link.html")); err != nil {
		t.Fatal(err)
	}
	for _, rel := range []string{"../outside.html", "/etc/hostname", "files/1/link.html"} {
		if s := resolveSnapshot(root, []Snapshot{{Path: rel}}); s != nil {
			t.Errorf("%s resolved to %s", rel, s.path)
		}
	}
	if s := resolveSnapshot(root, []Snapshot{{Path: "files/1/page.html", Saved: "d"}}); s == nil || s.saved != "d" {
		t.Errorf("page.html not resolved: %+v", s)
	}
}

// The converter re-executes the running binary as its sandboxed child; this
// runs it from a binary carrying the whole import pipeline, as the worker is.
func TestSnapshotConvertsInsideTheImportBinary(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "files", "4")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	page := filepath.Join(dir, "page.html")
	body := "<article><h1>Saved page</h1><p>" + strings.Repeat("Some readable text on a saved web page. ", 20) + "</p></article>"
	if err := os.WriteFile(page, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	pdf, done, err := websnapshot.Convert(context.Background(), page, websnapshot.Header{Title: "Saved page"})
	defer done()
	if err != nil {
		t.Fatalf("convert: %v", err)
	}
	if fi, err := os.Stat(pdf); err != nil || fi.Size() == 0 {
		t.Fatalf("no PDF: %v", err)
	}
}
