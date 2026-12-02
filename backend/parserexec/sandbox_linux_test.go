//go:build linux && (amd64 || arm64)

package parserexec

import (
	"context"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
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
// the database or the managed-identity endpoint.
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

const minimalPDF = "%PDF-1.4\n" +
	"1 0 obj<</Type/Catalog/Pages 2 0 R>>endobj\n" +
	"2 0 obj<</Type/Pages/Kids[3 0 R]/Count 1>>endobj\n" +
	"3 0 obj<</Type/Page/Parent 2 0 R/MediaBox[0 0 200 200]>>endobj\n" +
	"trailer<</Root 1 0 R>>\n%%EOF\n"
