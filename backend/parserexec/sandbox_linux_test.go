//go:build linux && (amd64 || arm64)

package parserexec

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"unsafe"

	"golang.org/x/sys/unix"
)

func needTool(t *testing.T, name string) {
	t.Helper()
	if _, err := exec.LookPath(name); err != nil {
		t.Skipf("%s not available", name)
	}
}

func needLandlock(t *testing.T) {
	t.Helper()
	if !FilesystemSandboxSupported() {
		t.Skip("kernel has no Landlock")
	}
}

// A parser that has been taken over must not be able to open a connection:
// that is how the bytes it can still read would leave, and how it would reach
// the database or a cloud metadata endpoint.
func TestSandboxDeniesNetwork(t *testing.T) {
	needTool(t, "bash")
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Skipf("cannot listen: %v", err)
	}
	defer ln.Close()
	// "started" proves the command itself ran, so a missing "connected" is a
	// refused connection and not a launcher that failed to start anything.
	script := fmt.Sprintf("echo started; exec 3<>/dev/tcp/%s && echo connected", strings.Replace(ln.Addr().String(), ":", "/", 1))

	// The same command connects when nothing confines it, so a refusal below
	// is the sandbox's doing.
	if out, err := exec.Command("bash", "-c", script).CombinedOutput(); err != nil || !strings.Contains(string(out), "connected") {
		t.Skipf("control connection failed (%v): %s", err, out)
	}
	for _, mode := range []string{"", "nofs"} {
		t.Setenv("PARSER_SANDBOX", mode)
		out, _ := Run(context.Background(), Limits{}, "bash", "-c", script)
		if !strings.Contains(string(out), "started") {
			t.Fatalf("PARSER_SANDBOX=%q: sandboxed command did not run: %s", mode, out)
		}
		if strings.Contains(string(out), "connected") {
			t.Errorf("PARSER_SANDBOX=%q: sandboxed child opened a TCP connection: %s", mode, out)
		}
	}
}

// Other users' uploads are staged in the same temp directory the parser's own
// input lives in. Only the file it was pointed at may be readable.
func TestSandboxHidesFilesNotNamedOnTheCommandLine(t *testing.T) {
	needTool(t, "cat")
	needLandlock(t)
	dir := t.TempDir()
	mine := filepath.Join(dir, "mine.pdf")
	theirs := filepath.Join(dir, "theirs.pdf")
	for p, body := range map[string]string{mine: "my upload", theirs: "someone else's upload"} {
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	out, err := Output(context.Background(), "cat", mine)
	if err != nil || string(out) != "my upload" {
		t.Fatalf("the named input must be readable: %v, %q", err, out)
	}
	// Named through a relative path, so it is not on the allow list.
	cmd, cancel, err := Command(context.Background(), Limits{}, "cat", "theirs.pdf")
	if err != nil {
		t.Fatal(err)
	}
	defer cancel()
	cmd.Dir = dir
	out, err = cmd.CombinedOutput()
	if err == nil {
		t.Errorf("a file that was not named as input was readable: %q", out)
	}
	if !strings.Contains(string(out), "ermission denied") {
		t.Errorf("expected cat to be refused the file, got: %q", out)
	}
}

func TestSandboxConfinesWritesToDeclaredDirs(t *testing.T) {
	needTool(t, "bash")
	needLandlock(t)
	allowed, other := t.TempDir(), t.TempDir()

	limits := Limits{WritableDirs: []string{allowed}}
	if out, err := Run(context.Background(), limits, "bash", "-c", "echo ok > "+filepath.Join(allowed, "out")); err != nil {
		t.Fatalf("writing in a declared directory failed: %v: %s", err, out)
	}
	if _, err := os.Stat(filepath.Join(allowed, "out")); err != nil {
		t.Fatalf("output file missing: %v", err)
	}
	out, err := Run(context.Background(), limits, "bash", "-c", "echo started; echo no > "+filepath.Join(other, "out"))
	if !strings.Contains(string(out), "started") {
		t.Fatalf("sandboxed command did not run: %s", out)
	}
	if err == nil {
		t.Error("write outside the declared directories succeeded")
	}
	if _, err := os.Stat(filepath.Join(other, "out")); err == nil {
		t.Error("a file was created outside the declared directories")
	}
}

// The secrets are in the server's environment. Scrubbing the child's own
// environment is no use if it can read its parent's through /proc.
func TestHardenProcessHidesParentEnvironment(t *testing.T) {
	needTool(t, "cat")
	if os.Geteuid() == 0 {
		t.Skip("root reads any process's environment; the server runs as a non-root UID")
	}
	// Without filesystem confinement, so that /proc is reachable at all and
	// the refusal is the non-dumpable flag's doing.
	t.Setenv("PARSER_SANDBOX", "nofs")
	environ := fmt.Sprintf("/proc/%d/environ", os.Getpid())

	if out, err := Output(context.Background(), "cat", environ); err != nil || len(out) == 0 {
		t.Skipf("control read of the parent environment failed (%v); nothing to prove", err)
	}
	if err := HardenProcess(); err != nil {
		t.Fatalf("HardenProcess: %v", err)
	}
	if out, err := Output(context.Background(), "cat", environ); err == nil {
		t.Errorf("child read its parent's environment after HardenProcess (%d bytes)", len(out))
	}
}

// The staging directories hide other uploads by being unlistable (package
// staging). The parser owns them, so it must not be able to change that.
func TestSandboxDeniesPermissionChanges(t *testing.T) {
	needTool(t, "bash")
	needTool(t, "chmod")
	dir := t.TempDir()
	hidden := filepath.Join(dir, "staging")
	if err := os.Mkdir(hidden, 0o300); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(hidden, 0o700) })

	for _, mode := range []string{"", "nofs"} {
		t.Setenv("PARSER_SANDBOX", mode)
		out, err := Run(context.Background(), Limits{WritableDirs: []string{dir}}, "bash", "-c", "echo started; chmod 700 "+hidden)
		if !strings.Contains(string(out), "started") {
			t.Fatalf("PARSER_SANDBOX=%q: sandboxed command did not run: %s", mode, out)
		}
		if err == nil {
			t.Errorf("PARSER_SANDBOX=%q: chmod succeeded inside the sandbox", mode)
		}
		st, statErr := os.Stat(hidden)
		if statErr != nil {
			t.Fatal(statErr)
		}
		if perm := st.Mode().Perm(); perm != 0o300 {
			t.Errorf("PARSER_SANDBOX=%q: directory mode changed to %o", mode, perm)
		}
	}
}

// The sandbox must not break the tools it wraps.
func TestSandboxedPopplerStillParses(t *testing.T) {
	needTool(t, "pdfinfo")
	pdf := filepath.Join(t.TempDir(), "one-page.pdf")
	if err := os.WriteFile(pdf, []byte(minimalPDF), 0o600); err != nil {
		t.Fatal(err)
	}
	if n := PDFPageCount(context.Background(), pdf); n != 1 {
		t.Errorf("PDFPageCount = %d, want 1", n)
	}
}

// qpdf too, with its input passed by descriptor and no new tasks.
func TestSandboxedQPDFStillParses(t *testing.T) {
	needTool(t, "qpdf")
	pdf := filepath.Join(t.TempDir(), "one-page.pdf")
	if err := os.WriteFile(pdf, []byte(minimalPDF), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := Run(context.Background(), Limits{}, "qpdf", "--json", pdf)
	// qpdf exits 3 for "succeeded with warnings", which a hand-made PDF earns.
	if !strings.Contains(string(out), `"pages"`) {
		t.Errorf("qpdf --json gave no page list (%v): %.300s", err, out)
	}
}

const minimalPDF = "%PDF-1.4\n" +
	"1 0 obj<</Type/Catalog/Pages 2 0 R>>endobj\n" +
	"2 0 obj<</Type/Pages/Kids[3 0 R]/Count 1>>endobj\n" +
	"3 0 obj<</Type/Page/Parent 2 0 R/MediaBox[0 0 200 200]>>endobj\n" +
	"trailer<</Root 1 0 R>>\n%%EOF\n"

// sandboxHelperArg makes this test binary, run as a sandboxed "parser", try
// one system call and print what became of it.
const sandboxHelperArg = "__parserexec-test-helper"

func init() {
	if len(os.Args) > 2 && os.Args[1] == sandboxHelperArg {
		os.Exit(sandboxHelper(os.Args[2:]))
	}
}

func sandboxHelper(args []string) int {
	report := func(err error) int {
		if err == nil {
			fmt.Println("allowed")
		} else {
			fmt.Println("refused:", err)
		}
		return 0
	}
	target := 0
	if len(args) > 1 {
		target, _ = strconv.Atoi(args[1])
	}
	switch args[0] {
	case "tgkill":
		// Signal 0 checks permission without delivering anything.
		return report(unix.Tgkill(target, target, 0))
	case "tgkill-self":
		return report(unix.Tgkill(os.Getpid(), unix.Gettid(), 0))
	case "tkill":
		_, _, errno := unix.RawSyscall(unix.SYS_TKILL, uintptr(target), 0, 0)
		return report(errnoErr(errno))
	case "rt_sigqueueinfo":
		var info [128]byte
		info[8] = 0xff // si_code = SI_QUEUE (-1), little-endian int at offset 8
		info[9], info[10], info[11] = 0xff, 0xff, 0xff
		_, _, errno := unix.RawSyscall(unix.SYS_RT_SIGQUEUEINFO, uintptr(target), 0, uintptr(unsafe.Pointer(&info[0])))
		return report(errnoErr(errno))
	case "clone-newuser":
		r, _, errno := unix.RawSyscall6(unix.SYS_CLONE, uintptr(unix.CLONE_NEWUSER|unix.SIGCHLD), 0, 0, 0, 0, 0)
		if errno == 0 && r == 0 {
			unix.RawSyscall(unix.SYS_EXIT, 0, 0, 0) // the child, should the filter have let it through
		}
		return report(errnoErr(errno))
	case "clone3":
		// struct clone_args, first version.
		var cl struct{ flags, pidfd, childTID, parentTID, exitSignal, stack, stackSize, tls uint64 }
		cl.flags = unix.CLONE_NEWUSER
		cl.exitSignal = uint64(unix.SIGCHLD)
		r, _, errno := unix.RawSyscall(unix.SYS_CLONE3, uintptr(unsafe.Pointer(&cl)), unsafe.Sizeof(cl), 0)
		if errno == 0 && r == 0 {
			unix.RawSyscall(unix.SYS_EXIT, 0, 0, 0)
		}
		return report(errnoErr(errno))
	}
	fmt.Println("unknown helper action", args[0])
	return 2
}

func errnoErr(e unix.Errno) error {
	if e == 0 {
		return nil
	}
	return e
}

// runHelper runs this test binary sandboxed, as a parser would be, and
// returns its one-line report.
func runHelper(t *testing.T, args ...string) string {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Skip(err)
	}
	// A Go program starts threads, so it is run as one that may.
	out, err := Run(context.Background(), Limits{ReadOnlyPaths: []string{self}, SpawnsTasks: true},
		self, append([]string{sandboxHelperArg}, args...)...)
	if err != nil {
		t.Fatalf("helper %v: %v: %s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// A parser runs as the worker's UID, so a signal it could send to another
// process could kill the worker. It may still signal itself, which is how
// abort() and the Go runtime's preemption work.
func TestSandboxRefusesSignalsToOtherProcesses(t *testing.T) {
	needTool(t, "sleep")
	other := exec.Command("sleep", "30")
	if err := other.Start(); err != nil {
		t.Skip(err)
	}
	defer func() { _ = other.Process.Kill(); _ = other.Wait() }()
	pid := strconv.Itoa(other.Process.Pid)

	// Unconfined, the same call is allowed (same UID), so a refusal below is
	// the filter's doing.
	t.Setenv("PARSER_SANDBOX", "off")
	if got := runHelper(t, "tgkill", pid); got != "allowed" {
		t.Skipf("control tgkill was not allowed: %q", got)
	}
	t.Setenv("PARSER_SANDBOX", "")

	for _, action := range []string{"tgkill", "tkill", "rt_sigqueueinfo"} {
		if got := runHelper(t, action, pid); !strings.HasPrefix(got, "refused: operation not permitted") {
			t.Errorf("%s at another process: %q, want it refused", action, got)
		}
	}
	if got := runHelper(t, "tgkill-self"); got != "allowed" {
		t.Errorf("tgkill at itself: %q, want it allowed", got)
	}
}

// unshare(2) is denied; clone must not be a way round it.
func TestSandboxRefusesNewNamespaces(t *testing.T) {
	if got := runHelper(t, "clone-newuser"); !strings.HasPrefix(got, "refused: operation not permitted") {
		t.Errorf("clone(CLONE_NEWUSER): %q, want EPERM", got)
	}
	// clone3's flags are out of the filter's sight, so the call is refused
	// as unimplemented, which sends the C library back to clone.
	if got := runHelper(t, "clone3"); !strings.HasPrefix(got, "refused: function not implemented") {
		t.Errorf("clone3: %q, want ENOSYS", got)
	}
}

// A parser that may not start tasks cannot fork.
func TestSandboxedParserCannotFork(t *testing.T) {
	needTool(t, "sh")
	if os.Geteuid() == 0 {
		t.Skip("RLIMIT_NPROC does not bind root; the worker runs as a non-root UID")
	}
	if !LimitsEnforced() {
		t.Skip("prlimit not available")
	}
	out, _ := Run(context.Background(), Limits{}, "sh", "-c", "echo started; (echo forked); echo done")
	if !strings.Contains(string(out), "started") {
		t.Fatalf("sandboxed command did not run: %s", out)
	}
	if strings.Contains(string(out), "forked") {
		t.Errorf("a parser without SpawnsTasks forked: %s", out)
	}
	out, err := Run(context.Background(), Limits{SpawnsTasks: true}, "sh", "-c", "(echo forked)")
	if err != nil || !strings.Contains(string(out), "forked") {
		t.Errorf("with SpawnsTasks the fork failed: %v: %s", err, out)
	}
}

// Every process can read every other's command line, so a staged upload's
// name must not be on a parser's (or the launcher's).
func TestSandboxKeepsInputNamesOffTheCommandLine(t *testing.T) {
	needTool(t, "cat")
	dir := t.TempDir()
	input := filepath.Join(dir, "unguessable-staged-name.pdf")
	if err := os.WriteFile(input, []byte("my upload"), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd, cancel, err := Command(context.Background(), Limits{}, "cat", input)
	if err != nil {
		t.Fatal(err)
	}
	defer cancel()
	if line := strings.Join(cmd.Args, " "); strings.Contains(line, "unguessable-staged-name") {
		t.Errorf("the input's name is on the command line: %s", line)
	}
	out, err := cmd.Output()
	if err != nil || string(out) != "my upload" {
		t.Fatalf("the input passed by descriptor was not readable: %v, %q", err, out)
	}
}

// With Landlock required, a system without it refuses to parse rather than
// parsing with the system-call filter alone; an operator's explicit
// PARSER_SANDBOX=nofs still wins.
func TestRequiredLandlockRefusesWithoutIt(t *testing.T) {
	needTool(t, "true")
	old := RequireLandlock
	oldAvail := landlockAvailable
	t.Cleanup(func() { RequireLandlock, landlockAvailable = old, oldAvail })

	RequireLandlock = true
	landlockAvailable = func() bool { return false }
	if _, err := Output(context.Background(), "true"); !errors.Is(err, ErrSandboxUnavailable) {
		t.Errorf("err = %v, want ErrSandboxUnavailable", err)
	}
	if err := CheckSandbox(); !errors.Is(err, ErrSandboxUnavailable) {
		t.Errorf("CheckSandbox = %v, want ErrSandboxUnavailable", err)
	}

	t.Setenv("PARSER_SANDBOX", "nofs")
	if err := CheckSandbox(); err != nil {
		t.Errorf("with PARSER_SANDBOX=nofs: %v", err)
	}

	RequireLandlock = false
	t.Setenv("PARSER_SANDBOX", "strict")
	if err := CheckSandbox(); !errors.Is(err, ErrSandboxUnavailable) {
		t.Errorf("PARSER_SANDBOX=strict: %v, want ErrSandboxUnavailable", err)
	}

	t.Setenv("PARSER_SANDBOX", "")
	if err := CheckSandbox(); err != nil {
		t.Errorf("best effort by default: %v", err)
	}
}

// Where the kernel has Landlock, requiring it changes nothing for a parse.
func TestRequiredLandlockParsesWithIt(t *testing.T) {
	needTool(t, "cat")
	needLandlock(t)
	old := RequireLandlock
	t.Cleanup(func() { RequireLandlock = old })
	RequireLandlock = true
	p := filepath.Join(t.TempDir(), "in.txt")
	if err := os.WriteFile(p, []byte("ok"), 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err := Output(context.Background(), "cat", p); err != nil || string(out) != "ok" {
		t.Fatalf("%v, %q", err, out)
	}
}
