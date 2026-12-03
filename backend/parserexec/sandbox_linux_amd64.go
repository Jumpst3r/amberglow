//go:build linux && amd64

package parserexec

import "golang.org/x/sys/unix"

// archDeniedSyscalls are denied calls that exist only on this architecture.
// arm64 has no chmod(2); its C library goes through fchmodat.
var archDeniedSyscalls = []uintptr{unix.SYS_CHMOD}
