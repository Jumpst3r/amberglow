package parserexec

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// The whole point of this package is that a parser child cannot read the
// worker's credentials out of its own environment, so that is the first thing
// worth proving.
func TestChildEnvironmentExcludesInheritedSecrets(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "sk-should-never-reach-a-parser")
	t.Setenv("POSTGRES_URL", "postgres://user:hunter2@db/technorag")

	if _, err := exec.LookPath("env"); err != nil {
		t.Skip("env(1) not available")
	}
	out, err := Output(context.Background(), "env")
	if err != nil {
		t.Fatalf("env: %v", err)
	}
	got := string(out)
	for _, leaked := range []string{"OPENAI_API_KEY", "sk-should-never-reach-a-parser", "POSTGRES_URL", "hunter2"} {
		if strings.Contains(got, leaked) {
			t.Errorf("child environment leaked %q:\n%s", leaked, got)
		}
	}
}

func TestChildEnvironmentKeepsScratchPaths(t *testing.T) {
	t.Setenv("TMPDIR", "/tmp/scratch-under-test")
	t.Setenv("HOME", "/tmp/scratch-under-test")

	env := childEnv()
	want := map[string]bool{
		"TMPDIR=/tmp/scratch-under-test": false,
		"HOME=/tmp/scratch-under-test":   false,
		"LC_ALL=C":                       false,
		"LANG=C":                         false,
	}
	for _, kv := range env {
		if _, ok := want[kv]; ok {
			want[kv] = true
		} else {
			t.Errorf("unexpected variable in child environment: %q", kv)
		}
	}
	for kv, seen := range want {
		if !seen {
			t.Errorf("missing %q from child environment", kv)
		}
	}
}

// A context without a deadline must still get one; an unbounded parser is how
// a single malformed PDF occupies a pipeline slot forever.
func TestCommandAppliesDefaultDeadline(t *testing.T) {
	cmd, cancel, err := Command(context.Background(), Limits{}, "env")
	if err != nil {
		t.Skipf("env(1) not available: %v", err)
	}
	defer cancel()
	if cmd.Cancel == nil {
		t.Fatal("expected a context-bound command, got one that can never be killed")
	}
}

func TestOutputRespectsContextDeadline(t *testing.T) {
	if _, err := exec.LookPath("sleep"); err != nil {
		t.Skip("sleep(1) not available")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()

	start := time.Now()
	if _, err := Output(ctx, "sleep", "30"); err == nil {
		t.Fatal("expected sleep to be killed by the deadline")
	}
	if elapsed := time.Since(start); elapsed > 10*time.Second {
		t.Fatalf("deadline did not kill the child promptly: took %s", elapsed)
	}
}

// Verifies that the rlimit wrapper is really in front of the child, rather
// than silently doing nothing, on images where prlimit exists.
func TestAddressSpaceLimitIsEnforced(t *testing.T) {
	if !LimitsEnforced() {
		t.Skip("prlimit(1) not available on this host")
	}
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("sh not available")
	}
	out, err := OutputWithLimits(context.Background(), Limits{AddressSpaceBytes: 512 << 20}, "sh", "-c", "ulimit -v")
	if err != nil {
		t.Fatalf("sh: %v", err)
	}
	got := strings.TrimSpace(string(out))
	// ulimit -v reports kibibytes: 512 MiB => 524288.
	if got != "524288" {
		t.Errorf("RLIMIT_AS not applied: ulimit -v = %q, want 524288", got)
	}
}

func TestPDFPageCountOnNonPDF(t *testing.T) {
	if _, err := exec.LookPath("pdfinfo"); err != nil {
		t.Skip("pdfinfo not available")
	}
	f, err := os.CreateTemp(t.TempDir(), "not-a-*.pdf")
	if err != nil {
		t.Fatal(err)
	}
	f.WriteString("this is not a PDF")
	f.Close()

	if n := PDFPageCount(context.Background(), f.Name()); n != 0 {
		t.Errorf("PDFPageCount on garbage = %d, want 0", n)
	}
}

func TestMissingBinaryIsAnError(t *testing.T) {
	if _, err := Output(context.Background(), "definitely-not-a-real-binary-xyz"); err == nil {
		t.Fatal("expected an error for a missing binary")
	}
}

// A child that prints without end is stopped at the stdout cap rather than
// filling the worker's memory.
func TestOutputStopsAChildPastItsStdoutCap(t *testing.T) {
	if _, err := exec.LookPath("yes"); err != nil {
		t.Skip("yes(1) not available")
	}
	start := time.Now()
	out, err := OutputWithLimits(context.Background(), Limits{StdoutBytes: 1 << 20}, "yes")
	if !errors.Is(err, ErrOutputTooLarge) {
		t.Fatalf("err = %v, want ErrOutputTooLarge", err)
	}
	if out != nil {
		t.Errorf("returned %d bytes of truncated output", len(out))
	}
	if elapsed := time.Since(start); elapsed > 10*time.Second {
		t.Fatalf("the child was not stopped promptly: took %s", elapsed)
	}

	out, err = OutputWithLimits(context.Background(), Limits{StdoutBytes: 1000}, "sh", "-c", "printf %01000d 0")
	if err != nil || len(out) != 1000 {
		t.Fatalf("output exactly at the cap: %d bytes, %v", len(out), err)
	}
}
