package staging

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestInitMovesTempFilesIntoAnUnlistableRoot(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX permissions")
	}
	base := t.TempDir()
	t.Setenv("TMPDIR", base)

	if err := Init(); err != nil {
		t.Fatalf("Init: %v", err)
	}
	root := filepath.Join(base, rootName)
	if got := os.TempDir(); got != root {
		t.Fatalf("TempDir = %q, want %q", got, root)
	}
	st, err := os.Stat(root)
	if err != nil {
		t.Fatal(err)
	}
	if perm := st.Mode().Perm(); perm != unlistable {
		t.Errorf("root mode = %o, want %o", perm, unlistable)
	}

	// The server's own use still works: create, reopen by name, remove.
	f, err := CreateTemp("upload-*.pdf")
	if err != nil {
		t.Fatalf("CreateTemp: %v", err)
	}
	name := f.Name()
	f.Close()
	if filepath.Dir(name) != root {
		t.Errorf("temp file %q is not in the staging root", name)
	}
	if _, err := os.ReadFile(name); err != nil {
		t.Errorf("reopening a staged file by name: %v", err)
	}
	if err := os.Remove(name); err != nil {
		t.Errorf("removing a staged file: %v", err)
	}

	// Calling it again must not nest a second root inside the first.
	if err := Init(); err != nil {
		t.Fatalf("second Init: %v", err)
	}
	if got := os.TempDir(); got != root {
		t.Errorf("second Init moved TempDir to %q", got)
	}

	if os.Geteuid() == 0 {
		return // root lists anything; the server runs as a non-root UID
	}
	if _, err := os.ReadDir(root); err == nil {
		t.Error("the staging root can be listed")
	}
}

func TestEnsureDirIsUnlistableAndIdempotent(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "a", "uploads")
	for i := 0; i < 2; i++ {
		if err := EnsureDir(dir); err != nil {
			t.Fatalf("EnsureDir #%d: %v", i+1, err)
		}
	}
	st, err := os.Stat(dir)
	if err != nil {
		t.Fatal(err)
	}
	if perm := st.Mode().Perm(); perm != unlistable {
		t.Errorf("mode = %o, want %o", perm, unlistable)
	}
	if err := os.WriteFile(filepath.Join(dir, "x.pdf"), []byte("x"), 0o600); err != nil {
		t.Errorf("writing into an unlistable directory: %v", err)
	}
	// So the test's own cleanup can remove it.
	t.Cleanup(func() { os.Chmod(dir, 0o700) })
}

// os.CreateTemp alone gives 32 random bits; a staged name must not be
// something a loop can find.
func TestTempNamesCarryAStrongToken(t *testing.T) {
	t.Setenv("TMPDIR", t.TempDir())
	f, err := CreateTemp("x-*.pdf")
	if err != nil {
		t.Fatal(err)
	}
	f.Close()
	d, err := MkdirTemp("work-")
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{f.Name(), d} {
		tok, _, _ := strings.Cut(filepath.Base(p), "-")
		if len(tok) != 32 {
			t.Errorf("%q: random prefix is %d hex chars, want 32", p, len(tok))
		}
	}
	if !strings.HasSuffix(f.Name(), ".pdf") {
		t.Errorf("pattern suffix lost: %q", f.Name())
	}
}
