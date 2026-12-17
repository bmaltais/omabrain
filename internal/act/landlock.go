package act

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"syscall"
	"unsafe"

	"golang.org/x/sys/unix"
)

// A confined run is enforced by the kernel with Landlock (docs/decisions.md,
// 2026-12-17). Landlock restricts the calling thread and what it starts, and
// the Go runtime cannot run code between fork and exec, so the command is
// started through omabrain itself: `omabrain __confined-exec -w DIR... --
// bash -c LINE` restricts its own thread, then replaces itself with bash.

// confinedArg is the first argument that makes omabrain the helper.
const confinedArg = "__confined-exec"

// The Landlock system calls, the same on every architecture.
const (
	sysCreateRuleset = 444
	sysAddRule       = 445
	sysRestrictSelf  = 446
	createVersion    = 1 // landlock_create_ruleset flag: return the ABI version
)

// The file system rights of Landlock, by the ABI that added them.
const (
	accExecute    = 1 << 0
	accWriteFile  = 1 << 1
	accReadFile   = 1 << 2
	accReadDir    = 1 << 3
	accRemoveDir  = 1 << 4
	accRemoveFile = 1 << 5
	accMakeChar   = 1 << 6
	accMakeDir    = 1 << 7
	accMakeReg    = 1 << 8
	accMakeSock   = 1 << 9
	accMakeFifo   = 1 << 10
	accMakeBlock  = 1 << 11
	accMakeSym    = 1 << 12
	accRefer      = 1 << 13 // ABI 2
	accTruncate   = 1 << 14 // ABI 3
	accIoctlDev   = 1 << 15 // ABI 5
)

// abiRights is every right that the ABI v knows.
func abiRights(v int) uint64 {
	all := uint64(accMakeSym<<1 - 1)
	if v >= 2 {
		all |= accRefer
	}
	if v >= 3 {
		all |= accTruncate
	}
	if v >= 5 {
		all |= accIoctlDev
	}
	return all
}

// landlockVersion is the ABI of the kernel, or an error when Landlock is off.
func landlockVersion() (int, error) {
	v, _, errno := syscall.Syscall(sysCreateRuleset, 0, 0, createVersion)
	if errno != 0 {
		return 0, fmt.Errorf("Landlock is not available on this kernel (%w)", errno)
	}
	return int(v), nil
}

func landlockSupported() error {
	_, err := landlockVersion()
	return err
}

// MaybeConfinedExec runs the helper when omabrain was started as one, and
// never returns then. main and a test binary call it first.
func MaybeConfinedExec() {
	if len(os.Args) > 1 && os.Args[1] == confinedArg {
		fmt.Fprintln(os.Stderr, "omabrain: confined run:", confinedExec(os.Args[2:]))
		os.Exit(126)
	}
}

// confinedExec restricts this thread to writing under the folders before "--",
// each given as `-w DIR`, then becomes the command after it. It returns only
// with the error that stopped it.
func confinedExec(args []string) error {
	var writable []string
	for len(args) >= 2 && args[0] == "-w" {
		writable, args = append(writable, args[1]), args[2:]
	}
	if len(args) < 2 || args[0] != "--" {
		return errors.New("bad arguments")
	}
	argv := args[1:]
	bin, err := exec.LookPath(argv[0])
	if err != nil {
		return err
	}
	runtime.LockOSThread() // the rules belong to this thread, and so does the exec
	if err := restrictWrites(writable); err != nil {
		return err
	}
	return syscall.Exec(bin, argv, os.Environ())
}

// restrictWrites lets this thread, and what it starts, write only under the
// folders (and the files of /dev: /dev/null and the terminal). It can read and
// run everything.
func restrictWrites(folders []string) error {
	v, err := landlockVersion()
	if err != nil {
		return err
	}
	handled := abiRights(v)
	read := uint64(accExecute|accReadFile|accReadDir) & handled
	devFiles := uint64(accReadFile|accWriteFile|accTruncate|accIoctlDev) & handled
	attr := unix.LandlockRulesetAttr{Access_fs: handled}
	fd, _, errno := syscall.Syscall(sysCreateRuleset, uintptr(unsafe.Pointer(&attr)), unsafe.Sizeof(attr), 0)
	if errno != 0 {
		return fmt.Errorf("landlock_create_ruleset: %w", errno)
	}
	defer syscall.Close(int(fd))
	rules := []struct {
		path   string
		rights uint64
	}{{"/", read}, {"/dev", read | devFiles}}
	for _, f := range folders {
		rules = append(rules, struct {
			path   string
			rights uint64
		}{f, handled})
	}
	for _, r := range rules {
		if err := addRule(int(fd), r.path, r.rights); err != nil {
			return err
		}
	}
	if err := unix.Prctl(unix.PR_SET_NO_NEW_PRIVS, 1, 0, 0, 0); err != nil {
		return fmt.Errorf("no_new_privs: %w", err)
	}
	if _, _, errno := syscall.Syscall(sysRestrictSelf, fd, 0, 0); errno != 0 {
		return fmt.Errorf("landlock_restrict_self: %w", errno)
	}
	return nil
}

func addRule(ruleset int, path string, rights uint64) error {
	dir, err := unix.Open(path, unix.O_PATH|unix.O_CLOEXEC|unix.O_DIRECTORY, 0)
	if err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	defer unix.Close(dir)
	rule := unix.LandlockPathBeneathAttr{Allowed_access: rights, Parent_fd: int32(dir)}
	if _, _, errno := syscall.Syscall6(sysAddRule, uintptr(ruleset), unix.LANDLOCK_RULE_PATH_BENEATH, uintptr(unsafe.Pointer(&rule)), 0, 0, 0); errno != 0 {
		return fmt.Errorf("landlock_add_rule %s: %w", path, errno)
	}
	return nil
}
