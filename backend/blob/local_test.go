package blob

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func newTestDir(t *testing.T) *DirStore {
	t.Helper()
	s, err := NewDirStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(SetStoreForTest(s))
	return s
}

type nopSeekCloser struct{ *bytes.Reader }

func (nopSeekCloser) Close() error { return nil }

func TestDirStoreRoundTrip(t *testing.T) {
	newTestDir(t)
	if err := UploadStream("doc-1.pdf", strings.NewReader("%PDF-hello")); err != nil {
		t.Fatal(err)
	}
	b, err := DownloadPDF("doc-1.pdf")
	if err != nil || string(b) != "%PDF-hello" {
		t.Fatalf("download = %q, %v", b, err)
	}
	if n, err := Size("doc-1.pdf"); err != nil || n != 10 {
		t.Errorf("size = %d, %v", n, err)
	}
	if err := UploadStream("doc-2.pdf", strings.NewReader("%PDF-other")); err != nil {
		t.Fatal(err)
	}
	if err := DeletePDF("doc-1.pdf"); err != nil {
		t.Fatal(err)
	}
	if err := DeletePDF("doc-1.pdf"); err != nil {
		t.Errorf("deleting a missing blob: %v", err)
	}
	if _, err := OpenStream("doc-1.pdf"); err == nil {
		t.Error("deleted blob still readable")
	}
	if b, _ := DownloadPDF("doc-2.pdf"); string(b) != "%PDF-other" {
		t.Errorf("other blob = %q", b)
	}
}

func TestDirStoreObjectSeeks(t *testing.T) {
	newTestDir(t)
	_ = UploadStream("doc.pdf", strings.NewReader("0123456789"))
	o, err := Open(context.Background(), "doc.pdf")
	if err != nil {
		t.Fatal(err)
	}
	defer o.Close()
	if o.Size() != 10 || !strings.HasPrefix(o.ETag(), `"`) || o.ModTime().IsZero() {
		t.Errorf("object = size %d etag %q", o.Size(), o.ETag())
	}
	if _, err := o.Seek(6, io.SeekStart); err != nil {
		t.Fatal(err)
	}
	rest, _ := io.ReadAll(o)
	if string(rest) != "6789" {
		t.Errorf("read after seek = %q", rest)
	}
}

func TestDirStorePrefixAndBlocks(t *testing.T) {
	s := newTestDir(t)
	ctx := context.Background()
	for _, n := range []string{"pagerange/d1/a.pdf", "pagerange/d1/b.pdf", "pagerange/d2/a.pdf"} {
		_ = UploadStream(n, strings.NewReader("x"))
	}
	if err := DeletePrefix(ctx, PageRangePrefix("d1")); err != nil {
		t.Fatal(err)
	}
	names, _ := s.List(ctx, "pagerange/")
	if len(names) != 1 || names[0] != "pagerange/d2/a.pdf" {
		t.Errorf("after DeletePrefix: %v", names)
	}

	for i, piece := range []string{"aa", "bb", "cc"} {
		if i == 1 {
			continue
		}
		if err := StageBlock(ctx, "upload.zip", i, nopSeekCloser{bytes.NewReader([]byte(piece))}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := CommitBlocks(ctx, "upload.zip", 3); !errors.Is(err, ErrMissingBlocks) {
		t.Errorf("commit with a missing piece = %v", err)
	}
	_ = StageBlock(ctx, "upload.zip", 1, nopSeekCloser{bytes.NewReader([]byte("XX"))})
	_ = StageBlock(ctx, "upload.zip", 1, nopSeekCloser{bytes.NewReader([]byte("bb"))}) // a retried piece replaces
	n, err := CommitBlocks(ctx, "upload.zip", 3)
	if err != nil || n != 6 {
		t.Fatalf("commit = %d, %v", n, err)
	}
	if b, _ := DownloadPDF("upload.zip"); string(b) != "aabbcc" {
		t.Errorf("assembled = %q", b)
	}
	if entries, _ := os.ReadDir(filepath.Join(s.root, blocksDir)); len(entries) != 0 {
		t.Errorf("pieces left after commit: %d", len(entries))
	}
}

func TestDirStoreRefusesEscapingNames(t *testing.T) {
	s := newTestDir(t)
	for _, n := range []string{"../x", "a/../../x", "/etc/passwd", ".blocks/x", ".tmp/y", "", "a\\b"} {
		if err := s.Put(context.Background(), n, strings.NewReader("x")); err == nil {
			t.Errorf("name %q accepted", n)
		}
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(s.root), "x")); err == nil {
		t.Error("a file was written outside the store")
	}
}

func TestDirStoreHonoursDeadline(t *testing.T) {
	s := newTestDir(t)
	_ = UploadStream("doc.pdf", strings.NewReader("data"))
	ctx, cancel := context.WithCancel(context.Background())
	rc, err := s.Get(ctx, "doc.pdf", 0)
	if err != nil {
		t.Fatal(err)
	}
	defer rc.Close()
	cancel()
	if _, err := rc.Read(make([]byte, 4)); err == nil {
		t.Error("read went on after the context ended")
	}
}

func TestNoStoreMeansOff(t *testing.T) {
	t.Cleanup(SetStoreForTest(nil))
	if Enabled() || DeletePDF("x") != nil || DeletePrefix(context.Background(), "p/") != nil {
		t.Error("without a store, Enabled is false and deletes are no-ops")
	}
	if _, err := OpenStream("x"); err == nil {
		t.Error("read without a store succeeded")
	}
}
