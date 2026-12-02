// Package blob stores the app's files: uploaded PDFs, their thumbnails, and
// staged imports. It names objects ("<docID>.pdf") and hands them to a Store.
//
// The core stores them in a directory (local.go): STORAGE_DIR, default
// ./storage, which every service that reads or writes files must share (a
// Docker volume). A deployment can bring its own store instead
// (ConfigureStore): the hosted service uses Azure Blob Storage.
package blob

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/Jumpst3r/amberglow/backend/logging"
)

// Info describes a stored object.
type Info struct {
	Size    int64
	ETag    string
	ModTime time.Time
}

// Store is where objects live. Names may contain "/".
type Store interface {
	// Put writes r under name, replacing any object there.
	Put(ctx context.Context, name string, r io.Reader) error
	// Get opens name from offset to its end; ctx bounds the whole read.
	Get(ctx context.Context, name string, offset int64) (io.ReadCloser, error)
	Stat(ctx context.Context, name string) (Info, error)
	// Delete removes name; a missing object is not an error.
	Delete(ctx context.Context, name string) error
	// List returns the names that start with prefix.
	List(ctx context.Context, prefix string) ([]string, error)
	// StageBlock keeps body as piece index of name, replacing an earlier
	// piece with that index; CommitBlocks assembles pieces 0..count-1 into
	// name and returns its size, or ErrMissingBlocks.
	StageBlock(ctx context.Context, name string, index int, body io.ReadSeekCloser) error
	CommitBlocks(ctx context.Context, name string, count int) (int64, error)
}

// ErrMissingBlocks is returned by CommitBlocks when a piece in the list was
// never staged (the upload is incomplete).
var ErrMissingBlocks = errors.New("blob: block list names a block that was not staged")

var errNotConfigured = errors.New("blob storage not configured")

// ConfigureStore, when a deployment sets it (from an init function), decides
// the store. Returning nil leaves storage off, as the hosted service's builds
// without Azure Storage settings always ran; the core's directory store is
// then not used.
var ConfigureStore func() Store

var store Store

// Init chooses the store: the deployment's, or the directory STORAGE_DIR.
func Init() {
	if ConfigureStore != nil {
		store = ConfigureStore()
		return
	}
	dir := strings.TrimSpace(os.Getenv("STORAGE_DIR"))
	if dir == "" {
		dir = "storage"
	}
	s, err := NewDirStore(dir)
	if err != nil {
		logging.Fatalf("[blob] storage directory %s: %v", dir, err)
	}
	store = s
	logging.Infof("[blob] storing files in %s", s.root)
}

// SetStoreForTest replaces the store until the returned function runs.
func SetStoreForTest(s Store) func() {
	prev := store
	store = s
	return func() { store = prev }
}

// Enabled reports whether there is a store.
func Enabled() bool { return store != nil }

// BlobName returns the canonical blob name for a given document ID.
func BlobName(docID string) string { return docID + ".pdf" }

// ThumbnailBlobName returns the blob name for a document's first-page preview
// image, rendered by the ingestion worker and served (low-res) on the public
// share landing page. Sits alongside the PDF as {docID}.thumb.png.
func ThumbnailBlobName(docID string) string { return docID + ".thumb.png" }

// UploadFromFile streams the file at path into a named blob, never reading
// the whole file into memory.
func UploadFromFile(blobName, path string) error {
	if store == nil {
		return errNotConfigured
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	return UploadStream(blobName, f)
}

// UploadStream uploads from an io.Reader to a named blob without buffering the
// full payload in memory.
func UploadStream(blobName string, r io.Reader) error {
	if store == nil {
		return errNotConfigured
	}
	return store.Put(context.Background(), blobName, r)
}

// DownloadPDF fetches a whole blob into memory.
func DownloadPDF(blobName string) ([]byte, error) {
	rc, err := OpenStream(blobName)
	if err != nil {
		return nil, err
	}
	defer rc.Close()
	return io.ReadAll(rc)
}

// OpenStream returns a streaming reader for the named blob. The caller MUST
// close the returned ReadCloser.
func OpenStream(blobName string) (io.ReadCloser, error) {
	if store == nil {
		return nil, errNotConfigured
	}
	return store.Get(context.Background(), blobName, 0)
}

// Size returns the size in bytes of a named blob, without downloading it.
func Size(blobName string) (int64, error) {
	if store == nil {
		return 0, errNotConfigured
	}
	info, err := store.Stat(context.Background(), blobName)
	return info.Size, err
}

// DeletePDF removes a blob. A missing blob, an empty name or no store at all
// is not an error.
func DeletePDF(blobName string) error {
	if store == nil || blobName == "" {
		return nil
	}
	return store.Delete(context.Background(), blobName)
}

// Copy duplicates one blob under another name, streaming it through this
// process rather than holding it in memory. Two documents never share a blob:
// deleting a document deletes its blob by name, so a copy has to own its own.
func Copy(srcName, dstName string) error {
	if store == nil {
		return errNotConfigured
	}
	if srcName == "" || dstName == "" || srcName == dstName {
		return errors.New("blob copy: distinct source and destination names required")
	}
	rc, err := OpenStream(srcName)
	if err != nil {
		return err
	}
	defer rc.Close()
	return UploadStream(dstName, rc)
}

// StageBlock stages body as piece index of blobName. Staging the same index
// again replaces it, so a retried piece is harmless. Pieces may arrive on
// different API replicas.
func StageBlock(ctx context.Context, blobName string, index int, body io.ReadSeekCloser) error {
	if store == nil {
		return errNotConfigured
	}
	return store.StageBlock(ctx, blobName, index, body)
}

// CommitBlocks assembles blobName from pieces 0..count-1 and returns the
// committed blob's size.
func CommitBlocks(ctx context.Context, blobName string, count int) (int64, error) {
	if store == nil {
		return 0, errNotConfigured
	}
	return store.CommitBlocks(ctx, blobName, count)
}

// WorkerDownloadTimeout bounds how long a worker may spend fetching a staged
// upload (a PDF, an RDF export, a .bib file or a PDFs archive) before the
// download is abandoned. OpenStream has no deadline, which is right for a
// handler streaming a PDF to a browser, but a worker's download that stalls
// would block its pipeline for ever. It is also well inside the worker's
// stale-claim timeout, so a stuck job fails on the replica holding it before
// another replica can reclaim it.
const WorkerDownloadTimeout = 5 * time.Minute

// OpenStreamTimeout is OpenStream with a deadline covering the whole
// download, not just the request. Closing the body releases the deadline.
func OpenStreamTimeout(blobName string, timeout time.Duration) (io.ReadCloser, error) {
	if store == nil {
		return nil, errNotConfigured
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	rc, err := store.Get(ctx, blobName, 0)
	if err != nil {
		cancel()
		return nil, err
	}
	return &cancelOnClose{ReadCloser: rc, cancel: cancel}, nil
}

// DownloadToFile streams a blob into f within timeout. It does not close f.
func DownloadToFile(blobName string, f *os.File, timeout time.Duration) error {
	rc, err := OpenStreamTimeout(blobName, timeout)
	if err != nil {
		return fmt.Errorf("open blob %s: %w", blobName, err)
	}
	defer rc.Close()
	if _, err := io.Copy(f, rc); err != nil {
		return fmt.Errorf("download blob %s: %w", blobName, err)
	}
	return nil
}

type cancelOnClose struct {
	io.ReadCloser
	cancel context.CancelFunc
}

func (c *cancelOnClose) Close() error {
	err := c.ReadCloser.Close()
	c.cancel()
	return err
}

// PageRangePrefix is the blob-name prefix that held a document's cached
// page-range subsets. The endpoint that wrote them is gone; the cleanup
// worker still removes any left under it when the document is deleted.
func PageRangePrefix(docID string) string { return "pagerange/" + docID + "/" }

// DeletePrefix removes every blob whose name starts with prefix. Missing blobs
// are not an error, and it is a no-op without a store.
func DeletePrefix(ctx context.Context, prefix string) error {
	if store == nil || prefix == "" {
		return nil
	}
	names, err := store.List(ctx, prefix)
	if err != nil {
		return err
	}
	for _, n := range names {
		if err := store.Delete(ctx, n); err != nil {
			return err
		}
	}
	return nil
}
