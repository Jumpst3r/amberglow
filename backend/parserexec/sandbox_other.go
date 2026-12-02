//go:build !linux || !(amd64 || arm64)

package parserexec

// The sandbox is built from Linux primitives (seccomp, Landlock, prctl) and
// its system-call filter is written for amd64 and arm64. On
// other systems — a developer's laptop — parsers run with the scrubbed
// environment and timeout only.

func sandboxWrap(sandboxMode, []string, []string, []string) (string, []string, bool) {
	return "", nil, false
}

// FilesystemSandboxSupported reports whether a parser's filesystem view can be
// confined on this system.
func FilesystemSandboxSupported() bool { return false }

// HardenProcess is a no-op outside Linux.
func HardenProcess() error { return nil }

func absPathArgs([]string) []string { return nil }
