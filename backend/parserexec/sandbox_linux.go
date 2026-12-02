//go:build linux && (amd64 || arm64)

package parserexec

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"syscall"
	"unsafe"

	"golang.org/x/sys/unix"
)

// The sandbox is applied by this same binary, re-executed as a tiny launcher:
//
//	<self> __parserexec-sandbox [-nofs] [-ro PATH]... [-rw DIR]... -- <cmd> <args>...
//
// The launcher restricts itself and then exec()s the command, so the
// restrictions are in force before the parser reads its first untrusted byte,
// and they survive every later exec. Doing it in a launcher rather than in the
// server process is what keeps the restrictions off the server itself.
//
// Three layers, each needing no privilege and no capability, so they work as
// the non-root, cap-dropped UID the container runs as:
//
//   - no_new_privs, so nothing the parser execs can gain privilege.
//   - A seccomp filter denying the system calls a parser has no use for and an
//     attacker has every use for: creating sockets (exfiltration, the database,
//     the managed-identity endpoint), reading another process's memory,
//     signalling other processes, and the kernel's larger attack surfaces.
//   - Landlock, where the kernel has it: the filesystem shrinks to the system
//     libraries (read-only), the files named on the command line (read-only)
//     and the directories the caller declared writable. Other users' staged
//     uploads in the temp directory, /proc, and everything else are out of
//     reach. Landlock also denies TCP and cross-domain signals where the kernel
//     supports those.
const sandboxArg = "__parserexec-sandbox"

func init() {
	if len(os.Args) > 1 && os.Args[1] == sandboxArg {
		// Never returns: either the target is exec'd or the process exits.
		runSandboxLauncher(os.Args[2:])
	}
}

// launcherExit is the status the launcher exits with when it cannot set the
// sandbox up. It refuses to run the parser unsandboxed.
const launcherExit = 126

func runSandboxLauncher(args []string) {
	// no_new_privs, seccomp and Landlock all attach to the calling thread, and
	// exec keeps the calling thread's. Pin it.
	runtime.LockOSThread()

	fail := func(format string, a ...any) {
		fmt.Fprintf(os.Stderr, "parserexec sandbox: "+format+"\n", a...)
		os.Exit(launcherExit)
	}

	var ro, rw []string
	useFS := true
	i := 0
parse:
	for i < len(args) {
		switch args[i] {
		case "-nofs":
			useFS = false
			i++
		case "-ro", "-rw":
			if i+1 >= len(args) {
				fail("%s needs a path", args[i])
			}
			if args[i] == "-ro" {
				ro = append(ro, args[i+1])
			} else {
				rw = append(rw, args[i+1])
			}
			i += 2
		case "--":
			i++
			break parse
		default:
			fail("unexpected argument %q", args[i])
		}
	}
	target := args[i:]
	if len(target) == 0 {
		fail("no command given")
	}

	if err := unix.Prctl(unix.PR_SET_NO_NEW_PRIVS, 1, 0, 0, 0); err != nil {
		fail("no_new_privs: %v", err)
	}
	if useFS {
		// Unsupported kernels are tolerated (the seccomp layer below still
		// applies); a kernel that has Landlock and rejects the ruleset is not.
		if err := applyLandlock(ro, rw); err != nil && !errors.Is(err, errLandlockUnsupported) {
			fail("landlock: %v", err)
		}
	}
	if err := applySeccomp(); err != nil {
		fail("seccomp: %v", err)
	}

	err := syscall.Exec(target[0], target, os.Environ())
	fail("exec %s: %v", target[0], err)
}

// ── seccomp ──────────────────────────────────────────────────────────────

// deniedSyscalls fail with EPERM inside the sandbox. A deny list rather than
// an allow list on purpose: the allow list for poppler, qpdf and the C library
// under them shifts with every distribution update, and a parser that dies on
// an unlisted but harmless call is an outage. What is listed here is what turns
// code execution in a parser into something worse.
var deniedSyscalls = []uintptr{
	// Network. The child inherits no socket (stdin is /dev/null, stdout and
	// stderr are pipes), so without socket(2) it has no network at all.
	unix.SYS_SOCKET, unix.SYS_CONNECT, unix.SYS_BIND, unix.SYS_LISTEN,
	unix.SYS_ACCEPT, unix.SYS_ACCEPT4,
	// Other processes: their memory, their descriptors, signals to them.
	unix.SYS_PTRACE, unix.SYS_PROCESS_VM_READV, unix.SYS_PROCESS_VM_WRITEV,
	unix.SYS_KCMP, unix.SYS_PIDFD_OPEN, unix.SYS_PIDFD_GETFD,
	unix.SYS_PIDFD_SEND_SIGNAL, unix.SYS_KILL,
	// Namespaces and mounts.
	unix.SYS_UNSHARE, unix.SYS_SETNS, unix.SYS_MOUNT, unix.SYS_UMOUNT2,
	unix.SYS_PIVOT_ROOT, unix.SYS_CHROOT,
	unix.SYS_OPEN_BY_HANDLE_AT, unix.SYS_NAME_TO_HANDLE_AT,
	// Permission changes. The staging directories are unlistable so that a
	// parser cannot find any upload but its own (package staging); it is the
	// owner of those directories, and these are the calls that would let it
	// hand itself the read bit back, by mode or by ACL.
	unix.SYS_FCHMOD, unix.SYS_FCHMODAT, unix.SYS_FCHMODAT2,
	unix.SYS_SETXATTR, unix.SYS_LSETXATTR, unix.SYS_FSETXATTR, unix.SYS_SETXATTRAT,
	// Kernel attack surface with a history and no use to a PDF parser.
	unix.SYS_BPF, unix.SYS_PERF_EVENT_OPEN, unix.SYS_USERFAULTFD,
	unix.SYS_IO_URING_SETUP, unix.SYS_IO_URING_ENTER, unix.SYS_IO_URING_REGISTER,
	unix.SYS_KEYCTL, unix.SYS_ADD_KEY, unix.SYS_REQUEST_KEY,
	unix.SYS_KEXEC_LOAD, unix.SYS_INIT_MODULE, unix.SYS_FINIT_MODULE,
	unix.SYS_DELETE_MODULE,
}

// Offsets into struct seccomp_data.
const (
	seccompDataNr   = 0
	seccompDataArch = 4
)

func auditArch() (uint32, bool) {
	switch runtime.GOARCH {
	case "amd64":
		return unix.AUDIT_ARCH_X86_64, true
	case "arm64":
		return unix.AUDIT_ARCH_AARCH64, true
	}
	return 0, false
}

func applySeccomp() error {
	arch, ok := auditArch()
	if !ok {
		return fmt.Errorf("no filter for GOARCH=%s", runtime.GOARCH)
	}
	// Classic BPF jump offsets are 8 bits; this program only ever jumps one
	// instruction, but its length field is 16.
	if n := 2 * (len(deniedSyscalls) + len(archDeniedSyscalls)); n > 4000 {
		return fmt.Errorf("filter too long (%d rules)", n)
	}
	stmt := func(code uint16, k uint32) unix.SockFilter {
		return unix.SockFilter{Code: code, K: k}
	}
	jump := func(code uint16, k uint32, jt, jf uint8) unix.SockFilter {
		return unix.SockFilter{Code: code, Jt: jt, Jf: jf, K: k}
	}
	deny := stmt(unix.BPF_RET|unix.BPF_K, unix.SECCOMP_RET_ERRNO|uint32(unix.EPERM))

	prog := []unix.SockFilter{
		// A system call made through another ABI has different numbers, so
		// the list below would not mean what it says. Kill instead.
		stmt(unix.BPF_LD|unix.BPF_W|unix.BPF_ABS, seccompDataArch),
		jump(unix.BPF_JMP|unix.BPF_JEQ|unix.BPF_K, arch, 1, 0),
		stmt(unix.BPF_RET|unix.BPF_K, unix.SECCOMP_RET_KILL_PROCESS),
		stmt(unix.BPF_LD|unix.BPF_W|unix.BPF_ABS, seccompDataNr),
	}
	if runtime.GOARCH == "amd64" {
		// The x32 ABI shares AUDIT_ARCH_X86_64 and offsets every number by
		// this bit: the classic way round a filter written for x86-64.
		const x32Bit = 0x40000000
		prog = append(prog,
			jump(unix.BPF_JMP|unix.BPF_JGE|unix.BPF_K, x32Bit, 0, 1),
			deny,
		)
	}
	for _, nr := range append(append([]uintptr{}, deniedSyscalls...), archDeniedSyscalls...) {
		prog = append(prog,
			jump(unix.BPF_JMP|unix.BPF_JEQ|unix.BPF_K, uint32(nr), 0, 1),
			deny,
		)
	}
	prog = append(prog, stmt(unix.BPF_RET|unix.BPF_K, unix.SECCOMP_RET_ALLOW))

	fprog := unix.SockFprog{Len: uint16(len(prog)), Filter: &prog[0]}
	if _, _, errno := unix.RawSyscall6(unix.SYS_PRCTL, unix.PR_SET_SECCOMP,
		unix.SECCOMP_MODE_FILTER, uintptr(unsafe.Pointer(&fprog)), 0, 0, 0); errno != 0 {
		return errno
	}
	runtime.KeepAlive(prog)
	return nil
}

// ── Landlock ─────────────────────────────────────────────────────────────

var errLandlockUnsupported = errors.New("landlock is not available on this kernel")

// landlockRulesetAttr mirrors struct landlock_ruleset_attr up to the fields
// used here. The size passed to the kernel grows with the ABI version, so an
// older kernel is never handed a field it does not know.
type landlockRulesetAttr struct {
	handledAccessFS  uint64 // ABI 1
	handledAccessNet uint64 // ABI 4
	scoped           uint64 // ABI 6
}

const (
	// Rights that exist in the first Landlock ABI.
	landlockFSv1 = unix.LANDLOCK_ACCESS_FS_EXECUTE | unix.LANDLOCK_ACCESS_FS_WRITE_FILE |
		unix.LANDLOCK_ACCESS_FS_READ_FILE | unix.LANDLOCK_ACCESS_FS_READ_DIR |
		unix.LANDLOCK_ACCESS_FS_REMOVE_DIR | unix.LANDLOCK_ACCESS_FS_REMOVE_FILE |
		unix.LANDLOCK_ACCESS_FS_MAKE_CHAR | unix.LANDLOCK_ACCESS_FS_MAKE_DIR |
		unix.LANDLOCK_ACCESS_FS_MAKE_REG | unix.LANDLOCK_ACCESS_FS_MAKE_SOCK |
		unix.LANDLOCK_ACCESS_FS_MAKE_FIFO | unix.LANDLOCK_ACCESS_FS_MAKE_BLOCK |
		unix.LANDLOCK_ACCESS_FS_MAKE_SYM

	// What a rule on a regular file (rather than a directory) may grant.
	landlockFileRights = unix.LANDLOCK_ACCESS_FS_EXECUTE | unix.LANDLOCK_ACCESS_FS_WRITE_FILE |
		unix.LANDLOCK_ACCESS_FS_READ_FILE | unix.LANDLOCK_ACCESS_FS_TRUNCATE |
		unix.LANDLOCK_ACCESS_FS_IOCTL_DEV

	landlockRead = unix.LANDLOCK_ACCESS_FS_EXECUTE | unix.LANDLOCK_ACCESS_FS_READ_FILE |
		unix.LANDLOCK_ACCESS_FS_READ_DIR
)

// systemReadOnly is what any dynamically linked tool needs to start and run:
// its binary, the loader and libraries, and their configuration (fonts, the
// loader cache, locale data). Paths that do not exist are skipped.
var systemReadOnly = []string{
	"/usr", "/bin", "/sbin", "/lib", "/lib32", "/lib64", "/etc",
	"/var/cache/fontconfig", "/var/lib/fontconfig",
	"/dev/urandom", "/dev/random", "/dev/zero",
}

func landlockABI() int {
	v, _, errno := unix.Syscall(unix.SYS_LANDLOCK_CREATE_RULESET, 0, 0, unix.LANDLOCK_CREATE_RULESET_VERSION)
	if errno != 0 {
		return 0
	}
	return int(v)
}

func applyLandlock(readOnly, writable []string) error {
	abi := landlockABI()
	if abi < 1 {
		return errLandlockUnsupported
	}

	attr := landlockRulesetAttr{handledAccessFS: landlockFSv1}
	size := unsafe.Sizeof(attr.handledAccessFS)
	if abi >= 2 {
		attr.handledAccessFS |= unix.LANDLOCK_ACCESS_FS_REFER
	}
	if abi >= 3 {
		attr.handledAccessFS |= unix.LANDLOCK_ACCESS_FS_TRUNCATE
	}
	if abi >= 4 {
		// No rule is added for these, so every TCP bind and connect is
		// refused. The seccomp filter already denies socket(2); this is the
		// second lock on the same door.
		attr.handledAccessNet = unix.LANDLOCK_ACCESS_NET_BIND_TCP | unix.LANDLOCK_ACCESS_NET_CONNECT_TCP
		size = unsafe.Offsetof(attr.scoped)
	}
	if abi >= 5 {
		attr.handledAccessFS |= unix.LANDLOCK_ACCESS_FS_IOCTL_DEV
	}
	if abi >= 6 {
		// No signals to, and no abstract-socket connections with, anything
		// outside the sandbox — the server process included.
		attr.scoped = unix.LANDLOCK_SCOPE_ABSTRACT_UNIX_SOCKET | unix.LANDLOCK_SCOPE_SIGNAL
		size = unsafe.Sizeof(attr)
	}

	fd, _, errno := unix.Syscall(unix.SYS_LANDLOCK_CREATE_RULESET, uintptr(unsafe.Pointer(&attr)), size, 0)
	if errno != 0 {
		return fmt.Errorf("create ruleset: %w", errno)
	}
	ruleset := int(fd)
	defer unix.Close(ruleset)

	handled := attr.handledAccessFS
	allow := func(path string, rights uint64, mustExist bool) error {
		pfd, err := unix.Open(path, unix.O_PATH|unix.O_CLOEXEC, 0)
		if err != nil {
			if !mustExist && errors.Is(err, unix.ENOENT) {
				return nil
			}
			return fmt.Errorf("open %s: %w", path, err)
		}
		defer unix.Close(pfd)
		var st unix.Stat_t
		if err := unix.Fstat(pfd, &st); err != nil {
			return fmt.Errorf("stat %s: %w", path, err)
		}
		rights &= handled
		if st.Mode&unix.S_IFMT != unix.S_IFDIR {
			rights &= landlockFileRights
		}
		if rights == 0 {
			return nil
		}
		rule := unix.LandlockPathBeneathAttr{Allowed_access: rights, Parent_fd: int32(pfd)}
		if _, _, errno := unix.Syscall6(unix.SYS_LANDLOCK_ADD_RULE, uintptr(ruleset),
			unix.LANDLOCK_RULE_PATH_BENEATH, uintptr(unsafe.Pointer(&rule)), 0, 0, 0); errno != 0 {
			return fmt.Errorf("add rule for %s: %w", path, errno)
		}
		return nil
	}

	for _, p := range systemReadOnly {
		if err := allow(p, landlockRead, false); err != nil {
			return err
		}
	}
	// Parsers are run with stdin on /dev/null and some reopen it.
	if err := allow("/dev/null", landlockRead|unix.LANDLOCK_ACCESS_FS_WRITE_FILE, false); err != nil {
		return err
	}
	for _, p := range readOnly {
		if err := allow(p, landlockRead, true); err != nil {
			return err
		}
	}
	for _, p := range writable {
		if err := allow(p, handled, true); err != nil {
			return err
		}
	}

	if _, _, errno := unix.Syscall(unix.SYS_LANDLOCK_RESTRICT_SELF, uintptr(ruleset), 0, 0); errno != 0 {
		return fmt.Errorf("restrict self: %w", errno)
	}
	return nil
}

// ── Parent side ──────────────────────────────────────────────────────────

// sandboxWrap returns the launcher command line that runs argv inside the
// sandbox, or ok=false when the sandbox is switched off or this binary cannot
// find itself.
func sandboxWrap(mode sandboxMode, readOnly, writable []string, argv []string) (name string, args []string, ok bool) {
	if mode == sandboxOff {
		return "", nil, false
	}
	self, err := os.Executable()
	if err != nil {
		return "", nil, false
	}
	args = []string{sandboxArg}
	if mode == sandboxNoFS {
		args = append(args, "-nofs")
	}
	for _, p := range readOnly {
		args = append(args, "-ro", p)
	}
	for _, p := range writable {
		args = append(args, "-rw", p)
	}
	args = append(args, "--")
	args = append(args, argv...)
	return self, args, true
}

// FilesystemSandboxSupported reports whether this kernel can confine a
// parser's filesystem view (Landlock). Without it the seccomp layer still
// applies.
func FilesystemSandboxSupported() bool { return landlockABI() >= 1 }

// HardenProcess makes this process's memory and environment unreadable to
// other processes of the same UID, which is what a parser child is.
//
// Every secret this server holds sits in its environment block and its heap,
// and /proc/<pid>/environ and /proc/<pid>/mem are readable by any process
// with the same UID unless the target is marked non-dumpable. The scrubbed
// child environment stops a parser from finding the secrets in its own
// environment; this stops it from reading them out of its parent's.
//
// Call it once, early in main. The flag is not inherited across exec, so the
// parser children themselves stay ordinary processes.
func HardenProcess() error {
	return unix.Prctl(unix.PR_SET_DUMPABLE, 0, 0, 0, 0)
}

// absPathArgs returns the arguments that name an existing file or directory
// by absolute path — the inputs a parser was pointed at.
func absPathArgs(args []string) []string {
	var out []string
	for _, a := range args {
		if !filepath.IsAbs(a) {
			continue
		}
		if _, err := os.Stat(a); err == nil {
			out = append(out, a)
		}
	}
	return out
}
