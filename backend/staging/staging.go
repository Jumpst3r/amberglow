// Package staging owns the scratch area where uploads wait to be processed.
//
// Every staged PDF is handed to a parser (poppler, qpdf) at some point, and a
// parser runs as the same UID as this server. Where the kernel has Landlock
// the parser sandbox confines each parser to its own input file. Where it
// does not, ordinary file permissions are all that stands between a parser
// that has been taken over and every other user's upload sitting next to its
// own — and ordinary permissions do not distinguish one same-UID process from
// another.
//
// What they can do is hide names. The staging root, and each fixed-name
// directory inside it, is made searchable but not readable: a file in it can
// be opened by anyone who knows its name, and nobody can list it. Staged
// files are named with 122 or more random bits, so a parser knows the path of
// the one file it was given and has no way to find another. The sandbox's
// system-call filter denies chmod and the xattr calls, so a parser cannot
// give the read bit back to itself.
//
// The server never lists these directories; it only ever opens paths it
// generated.
package staging

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
)

// rootName is fixed so that two processes sharing a temp directory (the API
// and a worker on one host) agree on where a staged file is.
const rootName = "techno-rag-staging"

// unlistable is write+search for the owner and nothing else: entries can be
// created, opened by name and removed, but the directory cannot be read.
const unlistable = 0o300

// Init creates the staging root under the current temp directory, makes it
// unlistable, and points this process's TMPDIR at it, so that everything that
// asks for a temp file — the handlers here, multipart upload spooling, the
// libraries underneath — stages inside it.
//
// Call it once, first thing in main. On failure the process keeps its
// previous temp directory and the error says so.
func Init() error {
	base := os.TempDir()
	if filepath.Base(base) == rootName {
		return nil // already initialised (or inherited from a parent that was)
	}
	root := filepath.Join(base, rootName)
	if err := EnsureDir(root); err != nil {
		return fmt.Errorf("staging root %s: %w", root, err)
	}
	if err := os.Setenv("TMPDIR", root); err != nil {
		return err
	}
	return nil
}

// EnsureDir creates dir (and any missing parents) and makes it unlistable.
// Use it for every fixed-name directory that holds staged files; the files
// themselves must then be given unguessable names.
func EnsureDir(dir string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	return os.Chmod(dir, unlistable)
}

// token returns 128 random bits as hex.
func token() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

// CreateTemp is os.CreateTemp("", pattern) with a name that cannot be
// guessed. os.CreateTemp's own random part is 32 bits, which a process able
// to try names in a loop gets through; this puts 128 bits in front of it.
func CreateTemp(pattern string) (*os.File, error) {
	t, err := token()
	if err != nil {
		return nil, err
	}
	return os.CreateTemp("", t+"-"+pattern)
}

// MkdirTemp is os.MkdirTemp("", pattern) with a name that cannot be guessed.
// The directory itself is an ordinary private one: whatever is put in it
// belongs to the one operation that made it.
func MkdirTemp(pattern string) (string, error) {
	t, err := token()
	if err != nil {
		return "", err
	}
	return os.MkdirTemp("", t+"-"+pattern)
}
