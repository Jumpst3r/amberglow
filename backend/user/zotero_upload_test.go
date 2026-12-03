package user

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

// stagingTempDir points TMPDIR at a fresh test directory. The staging
// directory made in it is unlistable (staging.EnsureDir), which t.TempDir's
// own cleanup cannot remove as a non-root user, so its mode is restored first
// (cleanups run last-registered first).
func stagingTempDir(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("TMPDIR", dir)
	t.Cleanup(func() { _ = os.Chmod(filepath.Join(dir, "techno-rag-zotero-imports"), 0o700) })
}

func TestZoteroUploadToken(t *testing.T) {
	t.Setenv("JWT_SECRET", "test-secret")
	now := time.Now()
	u := zoteroUpload{id: uuid.New(), size: 800 << 20 / 2, ext: ".zip", expires: now.Add(time.Hour)}
	tok, err := makeZoteroUploadToken("a@example.com", u)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(tok, "example") {
		t.Errorf("token carries the account: %s", tok)
	}

	got, err := parseZoteroUploadToken("a@example.com", tok, now)
	if err != nil {
		t.Fatalf("own token refused: %v", err)
	}
	if got.id != u.id || got.size != u.size || got.ext != u.ext || got.expires.Unix() != u.expires.Unix() {
		t.Errorf("round trip: got %+v, want %+v", got, u)
	}

	if _, err := parseZoteroUploadToken("b@example.com", tok, now); err == nil {
		t.Error("another account's token accepted")
	}
	if _, err := parseZoteroUploadToken("a@example.com", tok, now.Add(2*time.Hour)); err == nil {
		t.Error("expired token accepted")
	}
	b := []byte(tok)
	b[3] ^= 1
	if _, err := parseZoteroUploadToken("a@example.com", string(b), now); err == nil {
		t.Error("altered token accepted")
	}
	t.Setenv("JWT_SECRET", "other-secret")
	if _, err := parseZoteroUploadToken("a@example.com", tok, now); err == nil {
		t.Error("token accepted under another secret")
	}
}

func TestZoteroUploadChunkLengths(t *testing.T) {
	u := zoteroUpload{size: 2*zoteroChunkBytes + 5}
	if u.chunks() != 3 {
		t.Fatalf("chunks = %d, want 3", u.chunks())
	}
	if u.chunkLen(0) != zoteroChunkBytes || u.chunkLen(2) != 5 {
		t.Errorf("chunk lengths %d, %d", u.chunkLen(0), u.chunkLen(2))
	}
	exact := zoteroUpload{size: 2 * zoteroChunkBytes}
	if exact.chunks() != 2 || exact.chunkLen(1) != zoteroChunkBytes {
		t.Errorf("exact multiple: %d chunks, last %d", exact.chunks(), exact.chunkLen(1))
	}
}

func TestLocalZoteroUpload(t *testing.T) {
	stagingTempDir(t)
	const user = "a@example.com"
	size := zoteroChunkBytes + 10
	data := bytes.Repeat([]byte("0123456789abcdef"), int(size/16)+1)[:size]
	u := zoteroUpload{id: uuid.New(), size: size, ext: ".zip", expires: time.Now().Add(time.Hour)}
	if err := beginLocalZoteroUpload(user, u); err != nil {
		t.Fatal(err)
	}

	// Another account cannot write to it.
	if _, err := writeLocalZoteroChunk("b@example.com", u, 1, bytes.NewReader(data[zoteroChunkBytes:])); !errors.Is(err, errUploadGone) {
		t.Errorf("other account's write: %v", err)
	}
	// Last piece first, with a byte too many: refused, and not counted.
	tooLong := append(append([]byte{}, data[zoteroChunkBytes:]...), 'x')
	if _, err := writeLocalZoteroChunk(user, u, 1, bytes.NewReader(tooLong)); !errors.Is(err, errWrongChunkLength) {
		t.Errorf("over-long piece: %v", err)
	}
	if n, err := writeLocalZoteroChunk(user, u, 1, bytes.NewReader(data[zoteroChunkBytes:])); err != nil || n != 10 {
		t.Fatalf("last piece: n=%d err=%v", n, err)
	}
	if path, missing, err := finishLocalZoteroUpload(user, u); err != nil || path != "" || len(missing) != 1 || missing[0] != 0 {
		t.Fatalf("finish before all pieces: path=%q missing=%v err=%v", path, missing, err)
	}
	// A short piece is not counted either.
	if n, _ := writeLocalZoteroChunk(user, u, 0, bytes.NewReader(data[:100])); n != 100 {
		t.Fatalf("short piece wrote %d", n)
	}
	if path, _, _ := finishLocalZoteroUpload(user, u); path != "" {
		t.Fatal("finished with a short piece")
	}
	if _, err := writeLocalZoteroChunk(user, u, 0, bytes.NewReader(data[:zoteroChunkBytes])); err != nil {
		t.Fatal(err)
	}

	path, missing, err := finishLocalZoteroUpload(user, u)
	if err != nil || path == "" {
		t.Fatalf("finish: path=%q missing=%v err=%v", path, missing, err)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, data) {
		t.Error("assembled file differs from the upload")
	}
	// Handed over: no more pieces, no second finish.
	if _, err := writeLocalZoteroChunk(user, u, 0, bytes.NewReader(data[:zoteroChunkBytes])); !errors.Is(err, errUploadGone) {
		t.Errorf("write after finish: %v", err)
	}
	if _, _, err := finishLocalZoteroUpload(user, u); !errors.Is(err, errUploadGone) {
		t.Errorf("second finish: %v", err)
	}
}

func TestLocalZoteroUploadReplacedAndSwept(t *testing.T) {
	stagingTempDir(t)
	const user = "a@example.com"
	first := zoteroUpload{id: uuid.New(), size: 10, ext: ".zip", expires: time.Now().Add(time.Hour)}
	second := zoteroUpload{id: uuid.New(), size: 10, ext: ".rdf", expires: time.Now().Add(time.Hour)}
	if err := beginLocalZoteroUpload(user, first); err != nil {
		t.Fatal(err)
	}
	firstPath, _ := zoteroStagedPath(first.id.String(), first.ext)
	if err := beginLocalZoteroUpload(user, second); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(firstPath); !os.IsNotExist(err) {
		t.Errorf("replaced upload's file still there: %v", err)
	}
	if _, err := writeLocalZoteroChunk(user, first, 0, bytes.NewReader(make([]byte, 10))); !errors.Is(err, errUploadGone) {
		t.Errorf("write to replaced upload: %v", err)
	}

	secondPath, _ := zoteroStagedPath(second.id.String(), second.ext)
	sweepLocalZoteroUploads(time.Now().Add(zoteroUploadIdleTTL + time.Minute))
	if _, err := os.Stat(secondPath); !os.IsNotExist(err) {
		t.Errorf("idle upload's file not swept: %v", err)
	}
}
