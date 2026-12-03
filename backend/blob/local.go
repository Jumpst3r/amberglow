package blob

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

// DirStore keeps objects as files under a directory. Every service that
// reads or writes files (the API and the ingestion worker) must see the same
// directory: in docker-compose, one volume mounted in both.
//
// Writes go to a temporary file first and are renamed into place, so a
// reader never sees half an object. Upload pieces wait under .blocks/ until
// they are committed; pieces of an upload abandoned for a week are removed,
// as a cloud store would discard uncommitted blocks.
type DirStore struct {
	root string
}

const (
	tmpDir       = ".tmp"
	blocksDir    = ".blocks"
	abandonAfter = 7 * 24 * time.Hour
)

// NewDirStore uses dir, creating it if needed.
func NewDirStore(dir string) (*DirStore, error) {
	root, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	for _, d := range []string{root, filepath.Join(root, tmpDir), filepath.Join(root, blocksDir)} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			return nil, err
		}
	}
	return &DirStore{root: root}, nil
}

// path maps an object name to its file, refusing names that would leave the
// root or land in the store's own bookkeeping directories.
func (s *DirStore) path(name string) (string, error) {
	if name == "" || strings.HasPrefix(name, "/") || strings.Contains(name, "\\") || strings.ContainsRune(name, 0) {
		return "", fmt.Errorf("blob: invalid name %q", name)
	}
	clean := filepath.Clean(filepath.FromSlash(name))
	if clean == "." || clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("blob: invalid name %q", name)
	}
	first := strings.SplitN(clean, string(filepath.Separator), 2)[0]
	if first == tmpDir || first == blocksDir {
		return "", fmt.Errorf("blob: reserved name %q", name)
	}
	return filepath.Join(s.root, clean), nil
}

// writeAtomic copies r into a temporary file and renames it to dst.
func (s *DirStore) writeAtomic(dst string, r io.Reader) (int64, error) {
	if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
		return 0, err
	}
	tmp, err := os.CreateTemp(filepath.Join(s.root, tmpDir), "put-*")
	if err != nil {
		return 0, err
	}
	n, err := io.Copy(tmp, r)
	if err == nil {
		err = tmp.Sync()
	}
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(tmp.Name(), dst)
	}
	if err != nil {
		os.Remove(tmp.Name())
		return 0, err
	}
	return n, nil
}

// Put implements Store.
func (s *DirStore) Put(_ context.Context, name string, r io.Reader) error {
	p, err := s.path(name)
	if err != nil {
		return err
	}
	_, err = s.writeAtomic(p, r)
	return err
}

// Get implements Store.
func (s *DirStore) Get(ctx context.Context, name string, offset int64) (io.ReadCloser, error) {
	p, err := s.path(name)
	if err != nil {
		return nil, err
	}
	f, err := os.Open(p)
	if err != nil {
		return nil, err
	}
	if offset > 0 {
		if _, err := f.Seek(offset, io.SeekStart); err != nil {
			f.Close()
			return nil, err
		}
	}
	return &ctxFile{ctx: ctx, File: f}, nil
}

// ctxFile stops reading once ctx is done, as a network read would.
type ctxFile struct {
	ctx context.Context
	*os.File
}

func (f *ctxFile) Read(p []byte) (int, error) {
	if err := f.ctx.Err(); err != nil {
		return 0, err
	}
	return f.File.Read(p)
}

// Stat implements Store.
func (s *DirStore) Stat(_ context.Context, name string) (Info, error) {
	p, err := s.path(name)
	if err != nil {
		return Info{}, err
	}
	fi, err := os.Stat(p)
	if err != nil {
		return Info{}, err
	}
	if !fi.Mode().IsRegular() {
		return Info{}, fmt.Errorf("blob: %s is not an object", name)
	}
	etag := strconv.FormatInt(fi.Size(), 16) + "-" + strconv.FormatInt(fi.ModTime().UnixNano(), 16)
	return Info{Size: fi.Size(), ETag: etag, ModTime: fi.ModTime()}, nil
}

// Delete implements Store.
func (s *DirStore) Delete(_ context.Context, name string) error {
	p, err := s.path(name)
	if err != nil {
		return err
	}
	if err := os.Remove(p); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// List implements Store.
func (s *DirStore) List(_ context.Context, prefix string) ([]string, error) {
	var out []string
	err := filepath.WalkDir(s.root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(s.root, path)
		if d.IsDir() {
			if rel == tmpDir || rel == blocksDir {
				return filepath.SkipDir
			}
			return nil
		}
		name := filepath.ToSlash(rel)
		if strings.HasPrefix(name, prefix) {
			out = append(out, name)
		}
		return nil
	})
	sort.Strings(out)
	return out, err
}

// blockDir holds the staged pieces of one object.
func (s *DirStore) blockDir(name string) string {
	sum := sha256.Sum256([]byte(name))
	return filepath.Join(s.root, blocksDir, hex.EncodeToString(sum[:16]))
}

// StageBlock implements Store.
func (s *DirStore) StageBlock(_ context.Context, name string, index int, body io.ReadSeekCloser) error {
	if _, err := s.path(name); err != nil {
		return err
	}
	if index < 0 {
		return fmt.Errorf("blob: negative block index %d", index)
	}
	defer body.Close()
	_, err := s.writeAtomic(filepath.Join(s.blockDir(name), fmt.Sprintf("%08d", index)), body)
	return err
}

// CommitBlocks implements Store.
func (s *DirStore) CommitBlocks(ctx context.Context, name string, count int) (int64, error) {
	p, err := s.path(name)
	if err != nil {
		return 0, err
	}
	dir := s.blockDir(name)
	files := make([]*os.File, 0, count)
	defer func() {
		for _, f := range files {
			f.Close()
		}
	}()
	readers := make([]io.Reader, 0, count)
	for i := 0; i < count; i++ {
		f, err := os.Open(filepath.Join(dir, fmt.Sprintf("%08d", i)))
		if errors.Is(err, fs.ErrNotExist) {
			return 0, ErrMissingBlocks
		}
		if err != nil {
			return 0, err
		}
		files = append(files, f)
		readers = append(readers, f)
	}
	n, err := s.writeAtomic(p, io.MultiReader(readers...))
	if err != nil {
		return 0, err
	}
	os.RemoveAll(dir)
	s.pruneAbandoned()
	return n, nil
}

// pruneAbandoned removes the pieces of uploads untouched for abandonAfter,
// and temporary files a crash left behind.
func (s *DirStore) pruneAbandoned() {
	cutoff := time.Now().Add(-abandonAfter)
	for _, sub := range []string{blocksDir, tmpDir} {
		entries, _ := os.ReadDir(filepath.Join(s.root, sub))
		for _, e := range entries {
			if fi, err := e.Info(); err == nil && fi.ModTime().Before(cutoff) {
				os.RemoveAll(filepath.Join(s.root, sub, e.Name()))
			}
		}
	}
}
