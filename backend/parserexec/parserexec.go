// Package parserexec runs the external PDF tools — poppler (pdftotext,
// pdfinfo, pdftoppm) and qpdf — over files that arrived from users.
//
// Those binaries are C/C++ parsers pointed at attacker-controlled bytes, so
// they are the most likely place in this system for a memory-safety bug to
// turn into code execution. The container runs them as a non-root UID with
// all capabilities dropped and a read-only root filesystem; this package
// covers what the container cannot:
//
//   - Environment scrubbing. exec.Cmd inherits os.Environ() by default, which
//     would hand every parser child the server's database URL and API keys,
//     readable from /proc/self/environ by an exploited parser. Children
//     launched here get a fixed four-variable environment instead.
//
//   - Resource limits. A crafted PDF that makes poppler allocate without bound
//     takes down the whole worker, and every other in-flight job with it. Each
//     child is wrapped in prlimit(1) so it dies on its own rlimit instead.
//
//   - Timeouts. Broken xref tables can send older poppler versions into
//     parsing loops that never return. Calls without a deadline get one.
//
//   - A sandbox (Linux). Each child is started through a launcher that sets
//     no_new_privs, installs a seccomp filter (no sockets, no access to other
//     processes, no new namespaces) and, where the kernel has Landlock,
//     shrinks the filesystem to the system libraries, the input files named
//     on the command line and the directories the caller declared writable.
//     Input files reach the child as open descriptors, so their names are not
//     on its command line for other processes to read. A deployment can
//     require Landlock (RequireLandlock). See sandbox_linux.go.
//
//   - No new tasks. Unless a tool declares it starts threads, it runs with
//     RLIMIT_NPROC at 1 (Limits.SpawnsTasks).
//
// HardenProcess, called by the server at startup, covers the other direction:
// it stops a child reading the server's own environment and memory through
// /proc.
//
// Nothing here defends against a parser that is merely wrong; it bounds the
// blast radius of one that is exploitable.
package parserexec

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"
)

// DefaultTimeout bounds any call whose context carries no deadline of its
// own. Even a 200 MB upload finishes in seconds; this exists for pathological
// inputs, not for slow ones.
const DefaultTimeout = 60 * time.Second

// Limits are the rlimits applied to a parser child. The zero value means
// "use the default for that limit"; pass a Limits value to Command only when
// a specific tool genuinely needs more room.
type Limits struct {
	// AddressSpaceBytes caps RLIMIT_AS — the ceiling on the child's virtual
	// memory. This is the limit that actually stops an allocation bomb, and
	// it converts a container-wide OOM kill into a single failed job.
	AddressSpaceBytes int64
	// CPUSeconds caps RLIMIT_CPU. The context deadline already bounds wall
	// clock; this additionally stops a spin loop from burning a core for the
	// full timeout.
	CPUSeconds int
	// OutputBytes caps RLIMIT_FSIZE, for the tools that write a file
	// (pdftoppm's PNG, qpdf's rewritten PDF) rather than to stdout.
	OutputBytes int64
	// OpenFiles caps RLIMIT_NOFILE.
	OpenFiles int
	// StdoutBytes caps how much of the tool's stdout Output and
	// OutputWithLimits collect; zero means DefaultStdoutBytes. The output is
	// held in the worker's own memory, where RLIMIT_AS on the child does not
	// reach, and a small crafted PDF can make pdftotext or qpdf print
	// gigabytes. Past the cap the child is stopped and the call fails with
	// ErrOutputTooLarge.
	StdoutBytes int64
	// WritableDirs are the directories the tool may create and write files
	// in. Everything else is read-only or invisible to it (see the sandbox
	// notes on Command), so a tool that writes an output file needs its
	// directory named here. Give it a directory made for this one call, never
	// the shared temp directory: write access to a directory is write access
	// to everything in it.
	WritableDirs []string
	// ReadOnlyPaths are files or directories the tool may read besides the
	// system directories and the absolute paths in its arguments: a
	// directory of inputs the tool finds by itself, or the tool's own binary
	// when it lives outside the system directories.
	ReadOnlyPaths []string
	// SpawnsTasks lets the tool start threads and processes of its own, as
	// a Go program does. Without it the tool runs with RLIMIT_NPROC at 1: it
	// can create no thread and no process, so a parser that has been taken
	// over cannot fork-bomb the container's process table (and with it the
	// worker, which then cannot start a thread). poppler and qpdf need
	// neither.
	//
	// 1 is the only value with a fixed meaning: RLIMIT_NPROC is measured
	// against every task of the real UID, the worker's own threads and its
	// other parsers included (and, outside a user namespace, other
	// containers running as the same UID), so any higher value would fail a
	// legitimate thread at random under load. At 1, every fork and thread
	// of the tool fails, always, and the limit binds nothing but the tool.
	// (It is not enforced for root.)
	SpawnsTasks bool
}

// DefaultLimits suit every current caller: 2 GiB of address space is far more
// than qpdf --json needs on a large PDF but small enough to stop a bomb, and
// 512 MiB of output comfortably exceeds the 200 MB upload ceiling.
var DefaultLimits = Limits{
	AddressSpaceBytes: 2 << 30,   // 2 GiB
	CPUSeconds:        90,        // > any per-call timeout, so wall clock fires first
	OutputBytes:       512 << 20, // 512 MiB
	OpenFiles:         256,
}

func (l Limits) withDefaults() Limits {
	if l.AddressSpaceBytes <= 0 {
		l.AddressSpaceBytes = DefaultLimits.AddressSpaceBytes
	}
	if l.CPUSeconds <= 0 {
		l.CPUSeconds = DefaultLimits.CPUSeconds
	}
	if l.OutputBytes <= 0 {
		l.OutputBytes = DefaultLimits.OutputBytes
	}
	if l.OpenFiles <= 0 {
		l.OpenFiles = DefaultLimits.OpenFiles
	}
	return l
}

// childEnv is the entire environment a parser child sees. TMPDIR and HOME
// track the container's writable scratch (see backend/Dockerfile: the root
// filesystem is read-only and fontconfig, pulled in by poppler, insists on
// writing a cache under HOME). LC_ALL=C keeps pdftotext's output stable
// across hosts. PATH is deliberately omitted: binaries are resolved to an
// absolute path in the parent, so neither prlimit nor the parser needs to
// search for anything.
func childEnv() []string {
	tmp := os.Getenv("TMPDIR")
	if tmp == "" {
		tmp = os.TempDir()
	}
	home := os.Getenv("HOME")
	if home == "" {
		home = tmp
	}
	return []string{
		"TMPDIR=" + tmp,
		"HOME=" + home,
		"LC_ALL=C",
		"LANG=C",
	}
}

var (
	prlimitOnce sync.Once
	prlimitPath string
)

// lookupPrlimit resolves prlimit(1) once. It ships with util-linux and is
// present in the debian-bookworm-slim runtime image; it is absent from some
// developer machines and from the golang alpine build stage, where callers
// still get the scrubbed environment and the timeout, just not the rlimits.
func lookupPrlimit() string {
	prlimitOnce.Do(func() {
		if p, err := exec.LookPath("prlimit"); err == nil {
			prlimitPath = p
		}
	})
	return prlimitPath
}

// LimitsEnforced reports whether rlimits are actually being applied, so
// startup code can warn when a deployment is missing prlimit.
func LimitsEnforced() bool { return lookupPrlimit() != "" }

// sandboxMode selects how much of the sandbox is applied.
type sandboxMode int

const (
	sandboxFull sandboxMode = iota // seccomp + Landlock (where supported)
	sandboxNoFS                    // seccomp only
	sandboxOff                     // neither
)

// currentSandboxMode reads PARSER_SANDBOX. The sandbox is on unless a
// deployment turns it down: "nofs" keeps the system-call filter and drops the
// filesystem confinement, "off" drops both. These exist so an operator can
// get parsing back if a kernel or base-image change makes a layer misbehave;
// neither is a setting to run with. "strict" is the full sandbox, required
// (see RequireLandlock).
func currentSandboxMode() sandboxMode {
	switch sandboxSetting() {
	case "off":
		return sandboxOff
	case "nofs":
		return sandboxNoFS
	}
	return sandboxFull
}

func sandboxSetting() string {
	return strings.ToLower(strings.TrimSpace(os.Getenv("PARSER_SANDBOX")))
}

// RequireLandlock makes parsing refuse to run, rather than run with the
// system-call filter alone, when the kernel has no Landlock. Without
// Landlock a parser that has been taken over can read anything its UID can:
// the memory and open files of its sibling parsers through /proc, and with
// them other accounts' uploads. A deployment sets it from an init function (the hosted
// service does); PARSER_SANDBOX=strict sets it too. By default the sandbox
// degrades, with a warning at startup.
//
// PARSER_SANDBOX=nofs or off still wins: those are an operator's explicit
// recovery switches, not a degradation nobody chose.
var RequireLandlock bool

// ErrSandboxUnavailable is returned instead of running a parser when Landlock
// is required (RequireLandlock) and this system cannot provide it.
var ErrSandboxUnavailable = errors.New("parserexec: the parser sandbox requires Landlock, which this kernel does not provide; refusing to parse (PARSER_SANDBOX=nofs runs parsers without it)")

// landlockAvailable is FilesystemSandboxSupported, swappable in tests.
var landlockAvailable = FilesystemSandboxSupported

// LandlockRequired reports whether parsing refuses to run without Landlock.
func LandlockRequired() bool {
	return currentSandboxMode() == sandboxFull && (RequireLandlock || sandboxSetting() == "strict")
}

// SandboxStatus describes, for a startup log line, which layers are active.
func SandboxStatus() string {
	if _, _, ok := sandboxWrap(currentSandboxMode(), nil, nil, nil, false, []string{"true"}); !ok {
		return "off"
	}
	if currentSandboxMode() == sandboxNoFS || !landlockAvailable() {
		return "seccomp"
	}
	return "seccomp+landlock"
}

// CheckSandbox returns ErrSandboxUnavailable when Landlock is required and
// the sandbox would run without it, so a process can refuse to start rather
// than fail every parse. It returns nil whenever parsers can run.
func CheckSandbox() error {
	if LandlockRequired() && SandboxStatus() != "seccomp+landlock" {
		return ErrSandboxUnavailable
	}
	return nil
}

// Command builds the *exec.Cmd for one parser invocation: scrubbed
// environment, resolved absolute binary path, the sandbox, rlimits via
// prlimit where available, and a context deadline.
//
// Inside the sandbox the tool can read the system directories and any
// existing file or directory named by an absolute path in args, and can write
// only under limits.WritableDirs. It has no network. Callers wire up
// Stdout/Stderr and run it themselves; Output and Run cover the common shapes.
//
// prlimit execs the target in its own process rather than forking, so the
// context's kill still lands on the parser itself and the exit status is the
// parser's own.
//
// The returned CancelFunc also closes the input files passed to the child
// as descriptors, so call it once the command has finished.
func Command(ctx context.Context, limits Limits, bin string, args ...string) (*exec.Cmd, context.CancelFunc, error) {
	if err := CheckSandbox(); err != nil {
		return nil, nil, err
	}
	binPath, err := exec.LookPath(bin)
	if err != nil {
		return nil, nil, fmt.Errorf("parserexec: %q not found: %w", bin, err)
	}

	mode := currentSandboxMode()
	readOnly := absPathArgs(args)
	var passed []*os.File
	var passedFDs []int
	if mode != sandboxOff {
		// Inputs go to the parser as open descriptors, not as names other
		// parsers could read off its command line.
		if args, passed, passedFDs, readOnly, err = inputsByDescriptor(args, limits.WritableDirs); err != nil {
			return nil, nil, fmt.Errorf("parserexec: open input: %w", err)
		}
	}
	closePassed := func() {
		for _, f := range passed {
			f.Close()
		}
	}

	cancel := context.CancelFunc(func() {})
	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		ctx, cancel = context.WithTimeout(ctx, DefaultTimeout)
	}

	limits = limits.withDefaults()
	name := binPath
	full := args
	if p := lookupPrlimit(); p != "" {
		name = p
		rl := []string{
			"--as=" + strconv.FormatInt(limits.AddressSpaceBytes, 10),
			"--cpu=" + strconv.Itoa(limits.CPUSeconds),
			"--fsize=" + strconv.FormatInt(limits.OutputBytes, 10),
			"--nofile=" + strconv.Itoa(limits.OpenFiles),
			"--core=0", // no core dump of a process holding untrusted bytes
		}
		if !limits.SpawnsTasks {
			rl = append(rl, "--nproc=1") // no new thread or process (see Limits)
		}
		full = append(append(rl, "--", binPath), args...)
	}

	// The sandbox launcher goes outermost, so prlimit and the parser both run
	// inside it.
	if sName, sArgs, ok := sandboxWrap(mode, append(readOnly, limits.ReadOnlyPaths...), passedFDs, limits.WritableDirs,
		LandlockRequired(), append([]string{name}, full...)); ok {
		name, full = sName, sArgs
	}

	cmd := exec.CommandContext(ctx, name, full...)
	cmd.Env = childEnv()
	cmd.Stdin = nil // /dev/null; no parser here reads stdin
	cmd.Dir = os.TempDir()
	cmd.ExtraFiles = passed
	// Without this, a child that leaks a copy of its stdout pipe to a
	// grandchild can keep Wait blocked long after the kill.
	cmd.WaitDelay = 5 * time.Second
	return cmd, func() { cancel(); closePassed() }, nil
}

// DefaultStdoutBytes is the stdout cap of a call that sets none: far above
// the text of any real document (a thousand-page book is a few MB; its
// -bbox-layout XML some tens of MB), and well below what would endanger the
// worker.
const DefaultStdoutBytes = 256 << 20

// stderrBytes is how much of a tool's stderr is kept for the error message.
// The rest is dropped; stderr is only ever diagnostic.
const stderrBytes = 64 << 10

// ErrOutputTooLarge is returned when a tool's output passes its cap.
var ErrOutputTooLarge = errors.New("output too large")

// CappedBuffer collects at most Max bytes. Past that it either fails the
// write, setting Over and calling OnOver (Stop true), or drops the excess
// (Stop false).
//
// It holds its bytes.Buffer in a field rather than embedding it: embedded,
// the buffer's ReadFrom would be promoted, and io.Copy (which exec uses to
// fill a writer) would call it and never go through Write and its cap.
type CappedBuffer struct {
	buf    bytes.Buffer
	Max    int64
	Stop   bool
	OnOver func()
	Over   bool
}

func (b *CappedBuffer) Write(p []byte) (int, error) {
	room := b.Max - int64(b.buf.Len())
	if int64(len(p)) <= room {
		return b.buf.Write(p)
	}
	if room > 0 {
		b.buf.Write(p[:room])
	}
	if !b.Stop {
		return len(p), nil
	}
	if !b.Over {
		b.Over = true
		if b.OnOver != nil {
			b.OnOver()
		}
	}
	return 0, ErrOutputTooLarge
}

// Bytes returns what was collected.
func (b *CappedBuffer) Bytes() []byte { return b.buf.Bytes() }

// String returns what was collected.
func (b *CappedBuffer) String() string { return b.buf.String() }

// Output runs the tool and returns its stdout. Any stderr is folded into the
// error, which is what every current caller wants: stdout is the payload,
// stderr is only interesting when the run failed.
func Output(ctx context.Context, bin string, args ...string) ([]byte, error) {
	return OutputWithLimits(ctx, Limits{}, bin, args...)
}

// OutputWithLimits is Output with non-default rlimits.
func OutputWithLimits(ctx context.Context, limits Limits, bin string, args ...string) ([]byte, error) {
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	cmd, cancel, err := Command(ctx, limits, bin, args...)
	if err != nil {
		return nil, err
	}
	defer cancel()

	stdout := &CappedBuffer{Max: limits.StdoutBytes, Stop: true, OnOver: stop}
	if stdout.Max <= 0 {
		stdout.Max = DefaultStdoutBytes
	}
	stderr := &CappedBuffer{Max: stderrBytes}
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	err = cmd.Run()
	if stdout.Over {
		return nil, fmt.Errorf("%s: %w (more than %d bytes)", bin, ErrOutputTooLarge, stdout.Max)
	}
	if err != nil {
		return stdout.Bytes(), fmt.Errorf("%s: %w (stderr: %s)", bin, err, strings.TrimSpace(stderr.String()))
	}
	return stdout.Bytes(), nil
}

// Run runs the tool and returns its combined output, for the callers that
// write their result to a file and only read the stream to report failures.
// The combined bytes come back on error as well as on success, because qpdf
// signals "warnings, but the output is valid" with exit code 3 and callers
// need to inspect both.
func Run(ctx context.Context, limits Limits, bin string, args ...string) ([]byte, error) {
	cmd, cancel, err := Command(ctx, limits, bin, args...)
	if err != nil {
		return nil, err
	}
	defer cancel()

	// Diagnostics only (the result is a file): keep the first part.
	combined := &CappedBuffer{Max: stderrBytes}
	cmd.Stdout = combined
	cmd.Stderr = combined
	err = cmd.Run()
	return combined.Bytes(), err
}

// PDFPageCount returns the page count reported by pdfinfo, or 0 when the file
// cannot be read as a PDF.
func PDFPageCount(ctx context.Context, path string) int {
	n, _ := PDFInfo(ctx, path)
	return n
}

// pdfInfoKeys are the document-information fields PDFInfo keeps.
var pdfInfoKeys = map[string]bool{
	"Title": true, "Subject": true, "Keywords": true, "Author": true,
	"Creator": true, "Producer": true, "CreationDate": true, "ModDate": true,
}

// PDFInfo runs pdfinfo once and returns the page count (0 when the file
// cannot be read as a PDF) and the document-information fields the file
// declares (Title, Author, Subject, Keywords, Creator, Producer, CreationDate,
// ModDate), dates in ISO 8601. Fields the file leaves empty are absent.
func PDFInfo(ctx context.Context, path string) (int, map[string]string) {
	out, err := Output(ctx, "pdfinfo", "-isodates", path)
	if err != nil {
		return 0, nil
	}
	return ParsePDFInfo(string(out))
}

// ParsePDFInfo reads pdfinfo's output, as PDFInfo returns it.
func ParsePDFInfo(out string) (int, map[string]string) {
	pages := 0
	info := map[string]string{}
	for _, line := range strings.Split(out, "\n") {
		key, val, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		val = strings.TrimSpace(val)
		switch {
		case key == "Pages":
			pages, _ = strconv.Atoi(val)
		case pdfInfoKeys[key] && val != "":
			info[key] = val
		}
	}
	return pages, info
}
