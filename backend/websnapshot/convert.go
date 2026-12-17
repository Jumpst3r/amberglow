package websnapshot

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime/debug"
	"strings"
	"time"

	"github.com/Jumpst3r/amberglow/backend/parserexec"
)

// childArg makes this binary, re-executed, convert one snapshot and exit:
//
//	<self> __websnapshot-render <snapshot dir> <snapshot file> <work dir>
//
// The parent runs it through parserexec, so by the time the child reads the
// page it has no network, no credentials and, where the kernel has Landlock,
// sight of nothing but the snapshot's directory and its work directory.
const childArg = "__websnapshot-render"

// Exit statuses the parent maps back to errors.
const (
	exitFailed      = 1
	exitUnsupported = 3
	exitNoContent   = 4
	exitTimeout     = 5
)

const (
	headerFile = "header.json"
	outputFile = "snapshot.pdf"
)

func init() {
	if len(os.Args) > 1 && os.Args[1] == childArg {
		os.Exit(childMain(os.Args[2:]))
	}
}

// Convert turns the snapshot at htmlPath into a PDF in a fresh directory and
// returns its path with a cleanup that removes the directory. Images are read
// only from the snapshot's own directory, so the caller must have checked
// that htmlPath lies inside the export it came from.
func Convert(ctx context.Context, htmlPath string, hdr Header) (string, func(), error) {
	return convert(ctx, htmlPath, hdr, DefaultLimits)
}

func convert(ctx context.Context, htmlPath string, hdr Header, lim Limits) (string, func(), error) {
	noop := func() {}
	abs, err := filepath.Abs(htmlPath)
	if err != nil {
		return "", noop, err
	}
	fi, err := os.Lstat(abs)
	if err != nil {
		return "", noop, err
	}
	if !fi.Mode().IsRegular() {
		return "", noop, errors.New("snapshot is not a regular file")
	}
	if fi.Size() > lim.MaxHTMLBytes {
		return "", noop, fmt.Errorf("snapshot is larger than %d MB", lim.MaxHTMLBytes>>20)
	}

	work, err := os.MkdirTemp("", "websnapshot-")
	if err != nil {
		return "", noop, err
	}
	cleanup := func() { _ = os.RemoveAll(work) }
	fail := func(err error) (string, func(), error) {
		cleanup()
		return "", noop, err
	}
	hb, err := json.Marshal(hdr)
	if err != nil {
		return fail(err)
	}
	if err := os.WriteFile(filepath.Join(work, headerFile), hb, 0o600); err != nil {
		return fail(err)
	}

	self, err := os.Executable()
	if err != nil {
		return fail(err)
	}
	if resolved, err := filepath.EvalSymlinks(self); err == nil {
		self = resolved
	}

	ctx, cancel := context.WithTimeout(ctx, lim.Timeout+10*time.Second)
	defer cancel()
	out, err := parserexec.Run(ctx, parserexec.Limits{
		AddressSpaceBytes: 4 << 30,
		CPUSeconds:        int(lim.Timeout/time.Second) + 5,
		OutputBytes:       256 << 20,
		OpenFiles:         64,
		WritableDirs:      []string{work},
		ReadOnlyPaths:     []string{self},
		// The converter is this Go binary, whose runtime starts threads.
		SpawnsTasks: true,
	}, self, childArg, filepath.Dir(abs), abs, work)
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			switch exitErr.ExitCode() {
			case exitUnsupported:
				return fail(ErrUnsupportedScript)
			case exitNoContent:
				return fail(ErrNoContent)
			case exitTimeout:
				return fail(errors.New("converting the snapshot took too long"))
			}
		}
		return fail(fmt.Errorf("convert snapshot: %w: %s", err, firstLine(out)))
	}

	pdfPath := filepath.Join(work, outputFile)
	if err := checkPDF(pdfPath); err != nil {
		return fail(err)
	}
	return pdfPath, cleanup, nil
}

// checkPDF confirms the child left a PDF, not whatever else it might have
// been made to write.
func checkPDF(path string) error {
	fi, err := os.Lstat(path)
	if err != nil {
		return fmt.Errorf("converted snapshot missing: %w", err)
	}
	if !fi.Mode().IsRegular() || fi.Size() < 64 {
		return errors.New("converted snapshot is not a PDF")
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	head := make([]byte, 5)
	if _, err := io.ReadFull(f, head); err != nil || !bytes.Equal(head, []byte("%PDF-")) {
		return errors.New("converted snapshot is not a PDF")
	}
	return nil
}

func firstLine(b []byte) string {
	s := strings.TrimSpace(string(b))
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	if len(s) > 300 {
		s = s[:300]
	}
	return s
}

// childMain is the sandboxed side: read the page, typeset it, write the PDF.
func childMain(args []string) int {
	lim := DefaultLimits
	if len(args) != 3 {
		fmt.Fprintln(os.Stderr, "websnapshot: want <dir> <file> <work dir>")
		return exitFailed
	}
	dir, file, work := args[0], args[1], args[2]

	// The parent's deadline kills the process; this exits with a status the
	// parent can name, and a little before.
	time.AfterFunc(lim.Timeout, func() { os.Exit(exitTimeout) })
	debug.SetMemoryLimit(2 << 30)

	var hdr Header
	if hb, err := os.ReadFile(filepath.Join(work, headerFile)); err == nil {
		_ = json.Unmarshal(hb, &hdr)
	}
	pdf, err := renderFile(file, dir, hdr, lim)
	if err != nil {
		fmt.Fprintln(os.Stderr, "websnapshot:", err)
		switch {
		case errors.Is(err, ErrUnsupportedScript):
			return exitUnsupported
		case errors.Is(err, ErrNoContent):
			return exitNoContent
		}
		return exitFailed
	}
	if err := os.WriteFile(filepath.Join(work, outputFile), pdf, 0o600); err != nil {
		fmt.Fprintln(os.Stderr, "websnapshot:", err)
		return exitFailed
	}
	return 0
}

// renderFile reads and converts one snapshot in this process. The import
// never calls it directly; it runs inside the sandboxed child.
func renderFile(file, dir string, hdr Header, lim Limits) ([]byte, error) {
	f, err := os.Open(file)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	src, err := io.ReadAll(io.LimitReader(f, lim.MaxHTMLBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(src)) > lim.MaxHTMLBytes {
		return nil, fmt.Errorf("snapshot is larger than %d MB", lim.MaxHTMLBytes>>20)
	}
	doc, err := extract(src, dir, lim)
	if err != nil {
		return nil, err
	}
	return render(doc, hdr, lim)
}
