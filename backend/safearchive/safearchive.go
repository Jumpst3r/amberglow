// Package safearchive extracts user-supplied zip archives under explicit
// limits.
//
// Two archive paths in this system take an upload and unpack it: Zotero
// library exports and the optional companion-PDF zip on reference import.
// Both already anchored entry paths to the destination directory, so classic
// Zip Slip was covered; what neither bounded was expansion (TR-005). A few
// hundred kilobytes of zip can decompress to terabytes of zeros, and a zip
// with a million empty entries exhausts inodes instead. Either one takes down
// the worker and every job in flight with it, and on the self-hosted
// deployment the extraction target is a RAM-backed tmpfs, so "fills the disk"
// reads as "fills memory".
//
// The limits are enforced against bytes actually written, never against the
// sizes declared in the archive's own headers: those are attacker-controlled,
// and a bomb that lies about them is the whole point. Declared sizes are used
// only as a cheap pre-check, to reject an obvious bomb before decompressing
// anything.
//
// Non-regular entries — symlinks, devices, fifos — are skipped rather than
// materialized. Go's archive/zip writes a symlink entry as a regular file
// holding the target path, which is harmless in itself, but a later
// filepath.Abs check does not resolve symlinks, so refusing them outright
// keeps the traversal property enforced rather than incidental.
package safearchive

import (
	"archive/zip"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"strings"
)

// Limits bound what one archive may expand into. A zero field means the
// corresponding check is skipped, so callers should build on DefaultLimits
// rather than on the zero value.
type Limits struct {
	// MaxEntries caps the number of members, guarding against inode
	// exhaustion from an archive that is small but endless.
	MaxEntries int
	// MaxTotalBytes caps the total uncompressed size written across all
	// entries. This is the limit that matters: it must stay below the space
	// the extraction target actually has.
	MaxTotalBytes int64
	// MaxEntryBytes caps any single member.
	MaxEntryBytes int64
	// MaxRatio caps total uncompressed over total compressed. It is a
	// secondary signal — MaxTotalBytes is the real bound — and is set
	// generously, because the XML in a Zotero export legitimately compresses
	// an order of magnitude better than the PDFs beside it.
	MaxRatio float64
}

// DefaultLimits suit an archive of academic PDFs and metadata. Callers with a
// tighter upload cap should lower MaxTotalBytes to match it; see the
// deployment note on tmpfs sizing in docker-compose.yml.
var DefaultLimits = Limits{
	MaxEntries:    50_000,
	MaxTotalBytes: 1536 << 20, // 1.5 GiB — sized against the worker's 2g /tmp
	MaxEntryBytes: 512 << 20,  // no single paper in a library export is this big
	MaxRatio:      200,
}

// ErrLimitExceeded is returned when an archive exceeds one of its limits. The
// message is written to be shown to the person who uploaded the file: it says
// which limit was hit, without echoing entry names back.
type ErrLimitExceeded struct {
	Limit  string
	Detail string
}

func (e *ErrLimitExceeded) Error() string {
	return fmt.Sprintf("archive exceeds the %s limit (%s)", e.Limit, e.Detail)
}

// Extract unpacks zipPath into dest under limits. On any error the caller is
// expected to remove dest; every current caller already does, via defer.
func Extract(zipPath, dest string, limits Limits) error {
	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		return err
	}
	defer zr.Close()

	if limits.MaxEntries > 0 && len(zr.File) > limits.MaxEntries {
		return &ErrLimitExceeded{
			Limit:  "entry count",
			Detail: fmt.Sprintf("%d entries, maximum %d", len(zr.File), limits.MaxEntries),
		}
	}

	// Cheap pre-check on the declared sizes: a bomb that honestly declares
	// what it unpacks to is rejected here without decompressing a byte. The
	// sum is saturating, because the declared sizes are attacker-controlled
	// and a handful of entries claiming 2^64-1 each would otherwise wrap
	// around to a small total and pass.
	//
	// A bomb that understates its size does not get past this either, but not
	// because of anything here: archive/zip itself refuses to read an entry
	// whose declared size contradicts the stream. The running total in
	// writeEntry is what covers the rest — it is enforcement on bytes actually
	// written, which is the property worth having regardless of what the
	// reader happens to validate today.
	var declared uint64
	for _, f := range zr.File {
		if declared+f.UncompressedSize64 < declared {
			declared = math.MaxUint64
			break
		}
		declared += f.UncompressedSize64
	}
	if limits.MaxTotalBytes > 0 && declared > uint64(limits.MaxTotalBytes) {
		return &ErrLimitExceeded{
			Limit:  "total size",
			Detail: fmt.Sprintf("declares %s, maximum %s", humanBytes(int64(min(declared, math.MaxInt64))), humanBytes(limits.MaxTotalBytes)),
		}
	}

	if err := os.MkdirAll(dest, 0o755); err != nil {
		return err
	}
	absDest, err := filepath.Abs(dest)
	if err != nil {
		return err
	}

	var written, compressed int64
	for _, f := range zr.File {
		target, err := resolveEntry(absDest, f.Name)
		if err != nil {
			return err
		}

		if f.FileInfo().IsDir() {
			if err := os.MkdirAll(target, 0o755); err != nil {
				return err
			}
			continue
		}
		// Symlinks, devices, sockets and fifos are not part of any legitimate
		// library export; drop them rather than deciding what they mean.
		if !f.FileInfo().Mode().IsRegular() {
			continue
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}

		n, err := writeEntry(f, target, limits, written)
		if err != nil {
			return err
		}
		written += n
		compressed += int64(f.CompressedSize64)
	}

	// Ratio is checked once at the end, against real numbers: a per-entry
	// check would flag the single well-compressing RDF in an otherwise
	// ordinary export.
	if limits.MaxRatio > 0 && compressed > 0 {
		if ratio := float64(written) / float64(compressed); ratio > limits.MaxRatio {
			return &ErrLimitExceeded{
				Limit:  "compression ratio",
				Detail: fmt.Sprintf("expands %.0fx, maximum %.0fx", ratio, limits.MaxRatio),
			}
		}
	}
	return nil
}

// resolveEntry maps an archive member name to an absolute path inside root,
// rejecting anything that would land outside it.
func resolveEntry(absRoot, name string) (string, error) {
	if strings.ContainsRune(name, 0) {
		return "", errors.New("archive entry name contains a null byte")
	}
	clean := filepath.Clean("/" + name) // anchor to / so .. cannot escape
	target := filepath.Join(absRoot, clean)
	absTarget, err := filepath.Abs(target)
	if err != nil {
		return "", err
	}
	if absTarget != absRoot && !strings.HasPrefix(absTarget+string(os.PathSeparator), absRoot+string(os.PathSeparator)) {
		return "", fmt.Errorf("archive entry escapes destination: %q", name)
	}
	return absTarget, nil
}

// writeEntry copies one member to disk, stopping at the per-entry cap and at
// whatever remains of the total budget. It returns the bytes written.
func writeEntry(f *zip.File, target string, limits Limits, alreadyWritten int64) (int64, error) {
	rc, err := f.Open()
	if err != nil {
		return 0, err
	}
	defer rc.Close()

	// The reader is capped one byte above the allowance so that reaching the
	// cap is distinguishable from a file that merely ends there.
	allowance := int64(-1)
	if limits.MaxEntryBytes > 0 {
		allowance = limits.MaxEntryBytes
	}
	if limits.MaxTotalBytes > 0 {
		remaining := limits.MaxTotalBytes - alreadyWritten
		if remaining < 0 {
			remaining = 0
		}
		if allowance < 0 || remaining < allowance {
			allowance = remaining
		}
	}

	var src io.Reader = rc
	if allowance >= 0 {
		src = io.LimitReader(rc, allowance+1)
	}

	out, err := os.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o644)
	if err != nil {
		return 0, err
	}
	n, copyErr := io.Copy(out, src)
	closeErr := out.Close()
	if copyErr != nil {
		os.Remove(target)
		return 0, copyErr
	}
	if closeErr != nil {
		os.Remove(target)
		return 0, closeErr
	}

	if allowance >= 0 && n > allowance {
		os.Remove(target)
		if limits.MaxEntryBytes > 0 && n > limits.MaxEntryBytes {
			return 0, &ErrLimitExceeded{
				Limit:  "per-file size",
				Detail: fmt.Sprintf("a file exceeds %s", humanBytes(limits.MaxEntryBytes)),
			}
		}
		return 0, &ErrLimitExceeded{
			Limit:  "total size",
			Detail: fmt.Sprintf("unpacks to more than %s", humanBytes(limits.MaxTotalBytes)),
		}
	}
	return n, nil
}

// SafeJoin resolves rel against root and returns the absolute path only when
// it stays within root. Used for the attachment paths named inside a Zotero
// RDF, which are as untrusted as the archive that carried them. Returns ""
// when the path escapes.
func SafeJoin(root, rel string) string {
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return ""
	}
	target, err := resolveEntry(absRoot, rel)
	if err != nil {
		return ""
	}
	return target
}

func humanBytes(n int64) string {
	switch {
	case n >= 1<<30:
		return fmt.Sprintf("%.1f GB", float64(n)/(1<<30))
	case n >= 1<<20:
		return fmt.Sprintf("%d MB", n/(1<<20))
	default:
		return fmt.Sprintf("%d bytes", n)
	}
}
