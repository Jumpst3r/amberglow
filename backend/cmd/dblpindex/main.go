// Command dblpindex builds the local DBLP search index from the monthly
// dblp.xml.gz dump and publishes it to the index directory the API and the
// ingestion worker read.
//
// It is meant to run on a schedule. Most runs find the dump unchanged since
// the last build and exit within seconds; the run after a new dump appears
// does the real work.
//
// Configuration (environment):
//
//	DBLP_DUMP_FILE             the dblp.xml.gz dump to build from (download it
//	                           from https://dblp.org/xml/)
//	DBLP_DUMP_URL              instead, where to stream the dump from, e.g.
//	                           https://dblp.uni-trier.de/xml/dblp.xml.gz: an
//	                           unchanged dump is recognised by its ETag and not
//	                           downloaded, and a new one is checked against
//	                           the MD5 published beside it
//	DBLP_INDEX_DIR             directory to publish the index to (required)
//	DBLP_BUILD_DIR             scratch directory to build in (default the system temp dir)
//	DBLP_KEEP_VERSIONS         how many published indexes to retain (default 2)
//	DBLP_FORCE                 set to rebuild even when the dump has not changed
package main

import (
	"compress/gzip"
	"context"
	"fmt"
	"io"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/Jumpst3r/amberglow/backend/logging"
	"github.com/Jumpst3r/amberglow/backend/rag/dblpidx"
)

// progressEvery throttles build progress logging.
const progressEvery = 1_000_000

// remoteDump, when a deployment sets it (from an init function), finds the
// latest dump somewhere other than DBLP_DUMP_FILE (object storage, say) and
// returns it with a function that opens it.
var remoteDump func(ctx context.Context) (dumpInfo, func(context.Context) (io.ReadCloser, error), error)

type config struct {
	localDump string
	dumpURL   string
	indexDir  string
	buildDir  string
	keep      int
	force     bool
}

func configFromEnv() (config, error) {
	cfg := config{
		localDump: os.Getenv("DBLP_DUMP_FILE"),
		dumpURL:   strings.TrimSpace(os.Getenv("DBLP_DUMP_URL")),
		indexDir:  os.Getenv("DBLP_INDEX_DIR"),
		buildDir:  envOr("DBLP_BUILD_DIR", os.TempDir()),
		keep:      2,
		force:     os.Getenv("DBLP_FORCE") != "",
	}
	if cfg.localDump == "" && cfg.dumpURL == "" && remoteDump == nil {
		return cfg, fmt.Errorf("neither DBLP_DUMP_FILE nor DBLP_DUMP_URL is set")
	}
	if cfg.indexDir == "" {
		return cfg, fmt.Errorf("DBLP_INDEX_DIR is not set")
	}
	if v := os.Getenv("DBLP_KEEP_VERSIONS"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 {
			return cfg, fmt.Errorf("DBLP_KEEP_VERSIONS must be a positive integer, got %q", v)
		}
		cfg.keep = n
	}
	return cfg, nil
}

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func main() {
	log.SetFlags(log.LstdFlags | log.LUTC)

	cfg, err := configFromEnv()
	if err != nil {
		logging.Fatalf("[dblpindex] %v", err)
	}

	// A job that is being stopped should abandon the build rather than be
	// killed partway through writing the published file.
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	if err := run(ctx, cfg); err != nil {
		logging.Fatalf("[dblpindex] %v", err)
	}
}

func run(ctx context.Context, cfg config) error {
	// DBLP_DUMP_FILE builds from a dump already on disk and takes precedence
	// over DBLP_DUMP_URL, which takes precedence over remoteDump.
	open := func(ctx context.Context) (io.ReadCloser, error) { return os.Open(cfg.localDump) }

	var dump dumpInfo
	if cfg.localDump != "" {
		var err error
		if dump, err = localDump(cfg.localDump); err != nil {
			return err
		}
	} else if cfg.dumpURL != "" {
		var err error
		if dump, open, err = urlDump(ctx, cfg.dumpURL); err != nil {
			return err
		}
	} else {
		var err error
		if dump, open, err = remoteDump(ctx); err != nil {
			return err
		}
	}
	logging.Ctx(ctx).Infof("[dblpindex] latest dump: %s (%s, modified %s)",
		dump.name, humanBytes(dump.size), dump.modified.Format(time.RFC3339))

	// The ETag is the cheap, exact answer to "is this the dump we already
	// built from?" — cheaper than re-reading a gigabyte to find out.
	if !cfg.force {
		if m, err := dblpidx.ReadManifest(cfg.indexDir); err == nil {
			if m.SourceETag == dump.etag && m.SchemaVersion == dblpidx.SchemaVersion {
				// An index without a current browser copy gets one without
				// a rebuild.
				if len(m.BrowserShards) == 0 || m.BrowserSchemaVersion != dblpidx.BrowserSchemaVersion {
					logging.Ctx(ctx).Infof("[dblpindex] index %s has no current browser copy; building one", m.Version)
					if err := publishBrowser(ctx, cfg, m); err != nil {
						return err
					}
					return prune(cfg.indexDir, m, cfg.keep)
				}
				logging.Ctx(ctx).Infof("[dblpindex] index %s already built from this dump; nothing to do", m.Version)
				return nil
			}
			logging.Ctx(ctx).Infof("[dblpindex] rebuilding: published index %s was built from %s (schema %d)",
				m.Version, m.Source, m.SchemaVersion)
		}
	}

	version := versionFor(dump)
	file := "dblp-" + version + ".sqlite"
	scratch := filepath.Join(cfg.buildDir, file)
	defer os.Remove(scratch)

	stats, err := build(ctx, open, scratch, version)
	if err != nil {
		return err
	}
	logging.Ctx(ctx).Infof("[dblpindex] built %s: %d records (%d elements skipped) in %s",
		version, stats.Records, stats.Skipped, stats.Elapsed.Round(time.Second))
	// Before anything is published: a dump that did not arrive whole, or
	// fails its checksum, publishes nothing.
	if dump.verify != nil {
		if err := dump.verify(); err != nil {
			return err
		}
	}

	// Copy first, publish second: the manifest is what readers act on, so it
	// must not name a file that is still being written.
	published := filepath.Join(cfg.indexDir, file)
	if err := copyFile(scratch, published); err != nil {
		return err
	}
	manifest := &dblpidx.Manifest{
		SchemaVersion: dblpidx.SchemaVersion,
		Version:       version,
		File:          file,
		Records:       stats.Records,
		BuiltAt:       time.Now().UTC().Format(time.RFC3339),
		Source:        dump.name,
		SourceETag:    dump.etag,
	}
	if err := dblpidx.WriteManifest(cfg.indexDir, manifest); err != nil {
		os.Remove(published)
		return fmt.Errorf("publish manifest: %w", err)
	}
	logging.Ctx(ctx).Infof("[dblpindex] published %s", published)

	// The browser copy is built from the published file, once the scratch
	// copy is gone: scratch space may not hold both. A failure here leaves the
	// server index live and is retried on the next run.
	os.Remove(scratch)
	if err := publishBrowser(ctx, cfg, manifest); err != nil {
		return err
	}
	return prune(cfg.indexDir, manifest, cfg.keep)
}

// publishBrowser builds the offline edition's copy of a published index,
// gzips each shard into the index directory and records them in the manifest.
func publishBrowser(ctx context.Context, cfg config, m *dblpidx.Manifest) error {
	prefix := "dblp-browser-" + m.Version
	raw := filepath.Join(cfg.buildDir, prefix)
	defer func() {
		for i := 0; i < dblpidx.BrowserShards; i++ {
			os.Remove(dblpidx.BrowserShardPath(raw, i))
		}
	}()
	stats, err := dblpidx.BuildBrowser(ctx, filepath.Join(cfg.indexDir, m.File), raw)
	if err != nil {
		return fmt.Errorf("build browser index: %w", err)
	}
	var shards []dblpidx.BrowserShard
	var rawTotal, gzTotal int64
	for i := 0; i < dblpidx.BrowserShards; i++ {
		src := dblpidx.BrowserShardPath(raw, i)
		info, err := os.Stat(src)
		if err != nil {
			return err
		}
		file := filepath.Base(src) + ".gz"
		size, sum, err := dblpidx.GzipFile(src, filepath.Join(cfg.indexDir, file))
		if err != nil {
			return fmt.Errorf("publish browser index: %w", err)
		}
		os.Remove(src)
		shards = append(shards, dblpidx.BrowserShard{File: file, Bytes: size, RawBytes: info.Size(), SHA256: sum})
		rawTotal += info.Size()
		gzTotal += size
	}
	logging.Ctx(ctx).Infof("[dblpindex] built browser index: %d records, %d proceedings, %d shards, %s (%s gzipped) in %s",
		stats.Records, stats.Proceedings, len(shards), humanBytes(rawTotal), humanBytes(gzTotal), stats.Elapsed.Round(time.Second))
	m.BrowserSchemaVersion = dblpidx.BrowserSchemaVersion
	m.BrowserShards = shards
	if err := dblpidx.WriteManifest(cfg.indexDir, m); err != nil {
		for _, sh := range shards {
			os.Remove(filepath.Join(cfg.indexDir, sh.File))
		}
		return fmt.Errorf("publish manifest: %w", err)
	}
	logging.Ctx(ctx).Infof("[dblpindex] published browser index %s", prefix)
	return nil
}

// build streams the dump through the parser, never writing the ~5 GB of
// decompressed XML anywhere.
func build(ctx context.Context, open func(context.Context) (io.ReadCloser, error), path, version string) (*dblpidx.BuildStats, error) {
	body, err := open(ctx)
	if err != nil {
		return nil, err
	}
	defer body.Close()

	gz, err := gzip.NewReader(body)
	if err != nil {
		return nil, fmt.Errorf("decompress dump: %w", err)
	}
	defer gz.Close()

	logging.Ctx(ctx).Infof("[dblpindex] building %s", path)
	var lastLogged int64
	return dblpidx.Build(ctx, gz, path, version, func(n int64) {
		if n-lastLogged >= progressEvery {
			lastLogged = n
			logging.Ctx(ctx).Infof("[dblpindex]   %d records", n)
		}
	})
}

// dumpInfo identifies one dump.
type dumpInfo struct {
	name     string
	etag     string
	size     int64
	modified time.Time
	// verify, when set, checks after the build that the dump it read was
	// whole (urlDump).
	verify func() error
}

// localDump describes a dump already on disk. Its modification time and size
// stand in for an ETag: they change when the file does.
func localDump(path string) (dumpInfo, error) {
	info, err := os.Stat(path)
	if err != nil {
		return dumpInfo{}, fmt.Errorf("read dump %s: %w", path, err)
	}
	return dumpInfo{
		name:     path,
		etag:     fmt.Sprintf("%d-%d", info.ModTime().UnixNano(), info.Size()),
		size:     info.Size(),
		modified: info.ModTime(),
	}, nil
}

// versionFor names a build after the day its dump was modified, disambiguated
// by the dump's ETag so two dumps from the same day do not collide.
func versionFor(dump dumpInfo) string {
	etag := strings.Trim(dump.etag, `"\`)
	etag = strings.Map(func(r rune) rune {
		if (r >= '0' && r <= '9') || (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') {
			return r
		}
		return -1
	}, etag)
	if len(etag) > 8 {
		etag = etag[len(etag)-8:]
	}
	if etag == "" {
		etag = "nodigest"
	}
	return dump.modified.UTC().Format("20060102") + "-" + etag
}

// copyFile writes src to dst through a temporary name in the destination
// directory, so a reader scanning the directory never sees a partial index.
func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()

	tmp := dst + ".tmp"
	out, err := os.Create(tmp)
	if err != nil {
		return fmt.Errorf("create %s: %w", tmp, err)
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		os.Remove(tmp)
		return fmt.Errorf("copy to %s: %w", tmp, err)
	}
	if err := out.Sync(); err != nil {
		out.Close()
		os.Remove(tmp)
		return fmt.Errorf("sync %s: %w", tmp, err)
	}
	if err := out.Close(); err != nil {
		os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, dst)
}

// prune deletes the oldest published indexes, always keeping the live one.
// Retaining the previous build is what makes a rollback a manifest edit rather
// than a rebuild. Server indexes and browser copies are counted separately;
// a browser copy's shards go together.
func prune(dir string, m *dblpidx.Manifest, keep int) error {
	isBrowser := func(name string) bool {
		return strings.HasPrefix(name, "dblp-browser-") && strings.HasSuffix(name, ".sqlite.gz")
	}
	isServer := func(name string) bool {
		return strings.HasPrefix(name, "dblp-") && strings.HasSuffix(name, ".sqlite") && !isBrowser(name)
	}
	if err := pruneKind(dir, func(name string) string { return name }, m.File, isServer, keep); err != nil {
		return err
	}
	// "dblp-browser-<version>-<shard>.sqlite.gz" belongs to <version>.
	browserVersion := func(name string) string {
		base := strings.TrimSuffix(strings.TrimPrefix(name, "dblp-browser-"), ".sqlite.gz")
		if i := strings.LastIndex(base, "-"); i > 0 {
			return base[:i]
		}
		return base
	}
	return pruneKind(dir, browserVersion, m.Version, isBrowser, keep)
}

// pruneKind keeps the live build and the keep-1 newest others, where build
// names the build a matching file belongs to.
func pruneKind(dir string, build func(string) string, live string, match func(string) bool, keep int) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return fmt.Errorf("prune %s: %w", dir, err)
	}

	files := map[string][]string{}
	newest := map[string]time.Time{}
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !match(name) || build(name) == live {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		b := build(name)
		files[b] = append(files[b], name)
		if info.ModTime().After(newest[b]) {
			newest[b] = info.ModTime()
		}
	}
	builds := make([]string, 0, len(files))
	for b := range files {
		builds = append(builds, b)
	}
	sort.Slice(builds, func(i, j int) bool { return newest[builds[i]].After(newest[builds[j]]) })

	// keep counts the live build too, so only keep-1 older ones survive.
	for _, b := range builds[min(len(builds), keep-1):] {
		for _, name := range files[b] {
			path := filepath.Join(dir, name)
			if err := os.Remove(path); err != nil {
				logging.Errorf("[dblpindex] could not remove old index %s: %v", path, err)
				continue
			}
			logging.Infof("[dblpindex] removed old index %s", path)
		}
	}
	return nil
}

func humanBytes(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(unit), 0
	for v := n / unit; v >= unit; v /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %ciB", float64(n)/float64(div), "KMGTPE"[exp])
}
