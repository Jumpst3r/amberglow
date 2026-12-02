package dblpidx

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/Jumpst3r/amberglow/backend/logging"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"
)

// ManifestName is the file in the index directory that names the live index.
// It is written last by a build, so its presence means the index beside it is
// complete.
const ManifestName = "current.json"

// ErrUnavailable is returned when no index is loaded — the directory is not
// mounted, no build has published one yet, or the last one failed to open.
// Callers treat it as "skip DBLP enrichment", never as a reason to go online.
var ErrUnavailable = errors.New("dblpidx: no index available")

// closeGrace is how long a replaced index stays open after a swap, so queries
// already running against it finish rather than failing mid-flight.
const closeGrace = 5 * time.Minute

// Manifest describes the published index.
type Manifest struct {
	SchemaVersion int    `json:"schema_version"`
	Version       string `json:"version"`
	File          string `json:"file"`
	Records       int64  `json:"records"`
	BuiltAt       string `json:"built_at"`
	Source        string `json:"source"`
	SourceETag    string `json:"source_etag"`

	// The browser copy (BuildBrowser), gzipped shard by shard, for the
	// offline edition. Empty on a manifest written before browser copies
	// existed.
	BrowserSchemaVersion int            `json:"browser_schema_version,omitempty"`
	BrowserShards        []BrowserShard `json:"browser_shards,omitempty"`
}

// BrowserShard is one published, gzipped file of the browser copy.
type BrowserShard struct {
	File     string `json:"file"`
	Bytes    int64  `json:"bytes"`
	RawBytes int64  `json:"raw_bytes"`
	SHA256   string `json:"sha256"`
}

// ReadManifest loads the manifest from an index directory.
func ReadManifest(dir string) (*Manifest, error) {
	data, err := os.ReadFile(filepath.Join(dir, ManifestName))
	if err != nil {
		return nil, err
	}
	var m Manifest
	if err := json.Unmarshal(data, &m); err != nil {
		return nil, fmt.Errorf("parse %s: %w", ManifestName, err)
	}
	return &m, nil
}

// WriteManifest publishes a manifest. It is written to a temporary file and
// renamed so a reader never sees a half-written one.
func WriteManifest(dir string, m *Manifest) error {
	data, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	tmp := filepath.Join(dir, ManifestName+".tmp")
	if err := os.WriteFile(tmp, append(data, '\n'), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, filepath.Join(dir, ManifestName))
}

// Store holds the currently live index and swaps in new builds as they are
// published. It is safe for concurrent use; readers pay one atomic load.
type Store struct {
	dir string

	current atomic.Pointer[Index]

	mu     sync.Mutex
	loaded string // Version of the index in current, for change detection
}

// NewStore returns a store over an index directory. It does not load anything;
// call Reload, or Watch to keep it loaded.
func NewStore(dir string) *Store { return &Store{dir: dir} }

// Dir is the index directory this store reads.
func (s *Store) Dir() string { return s.dir }

// Get returns the live index, or ErrUnavailable if none is loaded.
func (s *Store) Get() (*Index, error) {
	if ix := s.current.Load(); ix != nil {
		return ix, nil
	}
	return nil, ErrUnavailable
}

// Reload reads the manifest and, if it names a version other than the loaded
// one, opens it and swaps it in. It is a no-op when the published version has
// not changed. The previous index is closed after a grace period so in-flight
// queries are not cut off.
func (s *Store) Reload() error {
	s.mu.Lock()
	defer s.mu.Unlock()

	m, err := ReadManifest(s.dir)
	if err != nil {
		return fmt.Errorf("read dblp index manifest: %w", err)
	}
	if m.File == "" {
		return fmt.Errorf("dblp index manifest names no file")
	}
	if m.Version == s.loaded && s.current.Load() != nil {
		return nil
	}

	path := filepath.Join(s.dir, m.File)
	ix, err := OpenIndex(path)
	if err != nil {
		return err
	}

	old := s.current.Swap(ix)
	s.loaded = m.Version
	logging.Infof("[dblpidx] loaded index %s (version %s, %d records)", path, ix.Version(), ix.Records())

	if old != nil {
		time.AfterFunc(closeGrace, func() {
			if err := old.Close(); err != nil {
				logging.Errorf("[dblpidx] closing replaced index %s: %v", old.Path(), err)
			}
		})
	}
	return nil
}

// Watch loads the index and re-checks the manifest on every tick until ctx is
// done. A failure to load is logged and retried on the next tick rather than
// returned: a missing mount at startup must not stop the process from serving
// everything that does not need DBLP.
func (s *Store) Watch(ctx context.Context, interval time.Duration) {
	if err := s.Reload(); err != nil {
		logging.Ctx(ctx).Errorf("[dblpidx] no index loaded from %s: %v", s.dir, err)
	}
	logging.GoForever("dblpidx.Store.Watch", func() {
		t := time.NewTicker(interval)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				if ix := s.current.Swap(nil); ix != nil {
					ix.Close()
				}
				return
			case <-t.C:
				if err := s.Reload(); err != nil {
					logging.Ctx(ctx).Errorf("[dblpidx] reload from %s: %v", s.dir, err)
				}
			}
		}
	})
}
