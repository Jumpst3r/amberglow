package safearchive

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type entry struct {
	name string
	body []byte
	mode os.FileMode
}

func writeZip(t *testing.T, entries []entry) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "test.zip")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()

	zw := zip.NewWriter(f)
	for _, e := range entries {
		hdr := &zip.FileHeader{Name: e.name, Method: zip.Deflate}
		if e.mode != 0 {
			hdr.SetMode(e.mode)
		}
		w, err := zw.CreateHeader(hdr)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(e.body); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return path
}

func testLimits() Limits {
	return Limits{MaxEntries: 100, MaxTotalBytes: 1 << 20, MaxEntryBytes: 512 << 10, MaxRatio: 200}
}

func TestExtractOrdinaryArchive(t *testing.T) {
	zipPath := writeZip(t, []entry{
		{name: "lib.rdf", body: []byte("<rdf/>")},
		{name: "files/1/paper.pdf", body: []byte("%PDF-1.7 ...")},
	})
	dest := filepath.Join(t.TempDir(), "out")
	if err := Extract(zipPath, dest, testLimits()); err != nil {
		t.Fatalf("Extract: %v", err)
	}
	got, err := os.ReadFile(filepath.Join(dest, "files/1/paper.pdf"))
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "%PDF-1.7 ..." {
		t.Errorf("content = %q", got)
	}
}

// The reason this package exists: a small archive of compressible zeros must
// not be allowed to write until the disk (or, on the worker, the tmpfs) is
// gone.
func TestExtractRejectsZipBomb(t *testing.T) {
	zipPath := writeZip(t, []entry{{name: "bomb", body: bytes.Repeat([]byte{0}, 8<<20)}})

	info, err := os.Stat(zipPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("bomb: %d compressed bytes -> 8 MiB uncompressed", info.Size())

	dest := filepath.Join(t.TempDir(), "out")
	err = Extract(zipPath, dest, testLimits())
	var limitErr *ErrLimitExceeded
	if !errors.As(err, &limitErr) {
		t.Fatalf("Extract = %v, want ErrLimitExceeded", err)
	}
}

// A bomb that lies about its uncompressed size must never produce an
// oversized extraction. It does not reach the byte counter: archive/zip
// refuses to read an entry whose declared size contradicts the stream, so the
// extraction fails with a format error and nothing is written. Asserting the
// outcome rather than the mechanism keeps this honest if that behaviour ever
// changes — the byte counter is the backstop either way.
func TestForgedSizeHeaderCannotProduceOversizedOutput(t *testing.T) {
	zipPath := writeZip(t, []entry{{name: "big", body: bytes.Repeat([]byte("A"), 4<<20)}})

	raw, err := os.ReadFile(zipPath)
	if err != nil {
		t.Fatal(err)
	}
	// Central directory file header: signature, then the uncompressed size at
	// offset 24. Go's zip writer puts the true sizes here (the local header
	// carries a data descriptor instead), and OpenReader reads this copy.
	idx := bytes.Index(raw, []byte("PK\x01\x02"))
	if idx < 0 {
		t.Fatal("no central directory found")
	}
	binary.LittleEndian.PutUint32(raw[idx+24:], 1<<10)
	if err := os.WriteFile(zipPath, raw, 0o600); err != nil {
		t.Fatal(err)
	}

	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		t.Fatal(err)
	}
	declared := zr.File[0].UncompressedSize64
	zr.Close()
	if declared != 1<<10 {
		t.Fatalf("forged header not picked up: declares %d", declared)
	}

	limits := testLimits()
	limits.MaxTotalBytes = 1 << 20
	limits.MaxEntryBytes = 1 << 20
	dest := filepath.Join(t.TempDir(), "out")
	if err := Extract(zipPath, dest, limits); err == nil {
		t.Fatal("Extract accepted an archive with a forged size header")
	}
	if data, err := os.ReadFile(filepath.Join(dest, "big")); err == nil && int64(len(data)) > limits.MaxEntryBytes {
		t.Errorf("oversized file left on disk: %d bytes", len(data))
	}
}

// Inflated declared sizes must be rejected by the pre-check, before anything
// is decompressed. This does not exercise the saturating sum itself — wrapping
// a uint64 would take billions of entries — but it does cover the path that
// sum guards, with the largest value the 32-bit header field can carry.
func TestInflatedDeclaredSizesAreRejectedUpFront(t *testing.T) {
	zipPath := writeZip(t, []entry{{name: "a", body: []byte("x")}, {name: "b", body: []byte("y")}})
	raw, err := os.ReadFile(zipPath)
	if err != nil {
		t.Fatal(err)
	}
	// Set both central-directory uncompressed sizes to 0xFFFFFFFF: 8 GB
	// declared against a 1 MiB budget.
	patched := 0
	for i := 0; i+28 < len(raw); i++ {
		if bytes.Equal(raw[i:i+4], []byte("PK\x01\x02")) {
			binary.LittleEndian.PutUint32(raw[i+24:], 0xFFFFFFFF)
			patched++
		}
	}
	if patched != 2 {
		t.Fatalf("patched %d central directory headers, want 2", patched)
	}
	if err := os.WriteFile(zipPath, raw, 0o600); err != nil {
		t.Fatal(err)
	}

	limits := testLimits()
	limits.MaxTotalBytes = 1 << 20
	err = Extract(zipPath, filepath.Join(t.TempDir(), "out"), limits)
	var limitErr *ErrLimitExceeded
	if !errors.As(err, &limitErr) || limitErr.Limit != "total size" {
		t.Fatalf("Extract = %v, want a total size limit error", err)
	}
}

func TestExtractRejectsTooManyEntries(t *testing.T) {
	var entries []entry
	for i := 0; i < 20; i++ {
		entries = append(entries, entry{name: filepath.Join("d", string(rune('a'+i))), body: []byte("x")})
	}
	limits := testLimits()
	limits.MaxEntries = 5

	err := Extract(writeZip(t, entries), filepath.Join(t.TempDir(), "out"), limits)
	var limitErr *ErrLimitExceeded
	if !errors.As(err, &limitErr) || limitErr.Limit != "entry count" {
		t.Fatalf("Extract = %v, want an entry count limit error", err)
	}
}

func TestExtractRejectsPerEntryOverflow(t *testing.T) {
	limits := testLimits()
	limits.MaxEntryBytes = 1 << 10
	limits.MaxTotalBytes = 1 << 30

	zipPath := writeZip(t, []entry{{name: "ok.txt", body: []byte("small")}, {name: "big.bin", body: bytes.Repeat([]byte("B"), 64<<10)}})
	err := Extract(zipPath, filepath.Join(t.TempDir(), "out"), limits)
	var limitErr *ErrLimitExceeded
	if !errors.As(err, &limitErr) || limitErr.Limit != "per-file size" {
		t.Fatalf("Extract = %v, want a per-file size limit error", err)
	}
}

// Zip Slip was already covered before this package; the test moves with the
// code so it stays covered.
func TestExtractRejectsTraversal(t *testing.T) {
	for _, name := range []string{"../escaped.txt", "a/../../escaped.txt", "/abs.txt"} {
		dest := filepath.Join(t.TempDir(), "out")
		err := Extract(writeZip(t, []entry{{name: name, body: []byte("x")}}), dest, testLimits())
		// An absolute or ..-prefixed name is either rejected outright or
		// clamped into dest; either is safe, escaping is not.
		if err == nil {
			parent := filepath.Dir(dest)
			if _, statErr := os.Stat(filepath.Join(parent, "escaped.txt")); statErr == nil {
				t.Errorf("%q escaped the destination", name)
			}
		}
	}
}

func TestExtractSkipsNonRegularEntries(t *testing.T) {
	zipPath := writeZip(t, []entry{
		{name: "real.txt", body: []byte("content")},
		{name: "link", body: []byte("/etc/passwd"), mode: os.ModeSymlink | 0o777},
	})
	dest := filepath.Join(t.TempDir(), "out")
	if err := Extract(zipPath, dest, testLimits()); err != nil {
		t.Fatalf("Extract: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(dest, "link")); !os.IsNotExist(err) {
		t.Errorf("symlink entry was materialized (err=%v)", err)
	}
	if _, err := os.Stat(filepath.Join(dest, "real.txt")); err != nil {
		t.Errorf("regular entry should still be extracted: %v", err)
	}
}

func TestExtractRejectsExtremeRatio(t *testing.T) {
	limits := testLimits()
	limits.MaxTotalBytes = 64 << 20
	limits.MaxEntryBytes = 64 << 20
	limits.MaxRatio = 10

	zipPath := writeZip(t, []entry{{name: "zeros", body: bytes.Repeat([]byte{0}, 4<<20)}})
	err := Extract(zipPath, filepath.Join(t.TempDir(), "out"), limits)
	var limitErr *ErrLimitExceeded
	if !errors.As(err, &limitErr) || limitErr.Limit != "compression ratio" {
		t.Fatalf("Extract = %v, want a compression ratio limit error", err)
	}
}

func TestSafeJoin(t *testing.T) {
	root := t.TempDir()
	if got := SafeJoin(root, "files/1/paper.pdf"); got != filepath.Join(root, "files/1/paper.pdf") {
		t.Errorf("SafeJoin(ordinary) = %q", got)
	}
	for _, rel := range []string{"../../etc/passwd", "a/../../../etc/passwd"} {
		got := SafeJoin(root, rel)
		if got != "" && !strings.HasPrefix(got, root) {
			t.Errorf("SafeJoin(%q) = %q, escaped root", rel, got)
		}
	}
}

func TestErrLimitExceededMessageNamesTheLimit(t *testing.T) {
	err := &ErrLimitExceeded{Limit: "total size", Detail: "unpacks to more than 1.5 GB"}
	msg := err.Error()
	if !strings.Contains(msg, "total size") || !strings.Contains(msg, "1.5 GB") {
		t.Errorf("unhelpful message: %q", msg)
	}
}
