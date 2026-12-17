package act

import (
	"context"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// The tests of what bubblewrap keeps a command from reaching besides files:
// sockets, other processes, the person's terminal, the environment. Every
// target is a scratch folder or a scratch socket.

const connectUnix = `import socket, sys
s = socket.socket(socket.AF_UNIX)
s.connect(sys.argv[1].replace("@", "\0", 1))
print("connected")
`

// listenSocket listens on a unix socket (a name that starts with "@" is an
// abstract one) and accepts until the test ends.
func listenSocket(t *testing.T, name string) {
	t.Helper()
	l, err := net.Listen("unix", name)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			c.Close()
		}
	}()
}

func TestConfinedRunCannotConnectToSocketsOutsideTheRoot(t *testing.T) {
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 is not installed")
	}
	tr := newTree(t)
	f := tr.fs(t)
	path := filepath.Join(tr.other, "s.sock")
	abstract := "@omabrain-confine-test-" + strconv.Itoa(os.Getpid())
	listenSocket(t, path)
	listenSocket(t, abstract)
	line := func(name string) string { return "python3 -c '" + connectUnix + "' " + name }
	for _, name := range []string{path, abstract} {
		// The socket answers from outside, so a failure inside is the sandbox's.
		if out, err := (FS{Root: tr.root}).Run(context.Background(), line(name), "", 10*time.Second); err != nil || !strings.Contains(out, "connected") {
			t.Fatalf("connect %s from outside: %q, %v", name, out, err)
		}
		out, err := confinedRun(t, f, line(name))
		if err != nil || strings.Contains(out, "connected") {
			t.Errorf("connect %s: out=%q err=%v, want a failure", name, out, err)
		}
	}
}

func TestConfinedRunSeesNoRuntimeFolderNoTmpAndNoOtherProcesses(t *testing.T) {
	tr := newTree(t)
	f := tr.fs(t)
	out, err := confinedRun(t, f, "ls -A /run; echo ---; ls -A /tmp; echo ---; ls /proc | grep -c '^[0-9]'")
	// /run is empty. /tmp holds the scratch folder of the turn and the parents
	// of the root, which are empty and read-only. /proc has the processes of
	// this sandbox only (bash, ls and grep).
	parts := strings.Split(out, "---\n")
	if err != nil || len(parts) != 3 || parts[0] != "exit 0\n" {
		t.Fatalf("out=%q err=%v", out, err)
	}
	rel, _ := filepath.Rel(os.TempDir(), tr.root)
	top, _, _ := strings.Cut(rel, "/")
	if got := strings.Fields(parts[1]); len(got) != 2 || !slices.Contains(got, top) || !slices.Contains(got, filepath.Base(f.Confine.Scratch)) {
		t.Errorf("/tmp holds %q, want the scratch folder and %s", got, top)
	}
	if n, _ := strconv.Atoi(strings.TrimSpace(parts[2])); n == 0 || n > 6 {
		t.Errorf("%d processes in /proc: %q", n, out)
	}
}

func TestConfinedRunKeepsAllowedReadsUnderTmp(t *testing.T) {
	tr := newTree(t)
	f := tr.fs(t, tr.other)
	out, err := confinedRun(t, f, "cat "+filepath.Join(tr.other, "data.txt")+"; touch "+filepath.Join(tr.other, "x")+" 2>&1; ls "+tr.sibling+" 2>&1")
	if err != nil || !strings.HasPrefix(out, "exit 2\nother\n") || strings.Contains(out, "secret.txt") {
		t.Errorf("out=%q err=%v: the allowed folder should read, the other not", out, err)
	}
	if _, err := os.Lstat(filepath.Join(tr.other, "x")); err == nil {
		t.Error("an allowed folder was written")
	}
}

func TestConfinedRunHasNoNetworkAndNoSessionVariables(t *testing.T) {
	tr := newTree(t)
	f := tr.fs(t)
	for _, kv := range []string{
		"DBUS_SESSION_BUS_ADDRESS=unix:path=/run/user/1/bus", "SSH_AUTH_SOCK=/tmp/agent", "WAYLAND_DISPLAY=wayland-1", "DISPLAY=:0",
		"XAUTHORITY=/tmp/xauth", "HYPRLAND_INSTANCE_SIGNATURE=abc", "TMUX=/tmp/tmux-1/default,1,0", "XDG_RUNTIME_DIR=/run/user/1",
		"OMABRAIN_TEST_API_KEY=sk-secret", "GOPROXY=https://proxy.golang.org",
	} {
		name, val, _ := strings.Cut(kv, "=")
		t.Setenv(name, val)
	}
	out, err := confinedRun(t, f, "env")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"DBUS_SESSION_BUS_ADDRESS", "SSH_AUTH_SOCK", "WAYLAND_DISPLAY", "DISPLAY", "XAUTHORITY", "HYPRLAND_INSTANCE_SIGNATURE", "TMUX", "XDG_RUNTIME_DIR", "OMABRAIN_TEST_API_KEY"} {
		if strings.Contains(out, name+"=") {
			t.Errorf("%s is in the environment of a confined run:\n%s", name, out)
		}
	}
	for _, want := range []string{"\nPATH=", "\nHOME=", "\nTMPDIR=" + f.Confine.Scratch + "\n", "\nGOPROXY=off\n"} {
		if !strings.Contains(out, want) {
			t.Errorf("the environment has no %s:\n%s", strings.TrimSpace(want), out)
		}
	}
	// The network is a namespace of its own: no device but a loopback.
	out, err = confinedRun(t, f, "tail -n +3 /proc/net/dev | cut -d: -f1 | tr -d ' ' | grep -v '^lo$'")
	if err != nil || out != "exit 1\n" {
		t.Errorf("network devices: %q, %v", out, err)
	}
}

func TestConfinedRunLeavesNoBackgroundProcessBehind(t *testing.T) {
	t.Parallel()
	tr := newTree(t)
	f := tr.fs(t)
	mark := filepath.Join(tr.root, "late")
	out, err := confinedRun(t, f, "(sleep 0.3; touch late) >/dev/null 2>&1 & echo started")
	if err != nil || out != "exit 0\nstarted\n" {
		t.Fatalf("out=%q err=%v", out, err)
	}
	time.Sleep(700 * time.Millisecond)
	if _, err := os.Lstat(mark); err == nil {
		t.Error("a background process outlived the run")
	}
}

// helperTTY names the file where the child of the test below leaves its result.
const helperTTY = "OMABRAIN_TEST_TTY_RESULT"

// TestConfinedRunHasNoControllingTerminal: a command that opens /dev/tty can
// push keystrokes into the person's terminal (TIOCSTI). The test makes a
// pseudo-terminal the controlling one of a child of the test binary, and the
// child opens /dev/tty from a plain run and from a confined run.
func TestConfinedRunHasNoControllingTerminal(t *testing.T) {
	if result := os.Getenv(helperTTY); result != "" {
		tr := newTree(t)
		f := tr.fs(t)
		if f.Confine.NoRun != "" {
			os.WriteFile(result, []byte("skip "+f.Confine.NoRun), 0o644)
			return
		}
		plain, _ := (FS{Root: tr.root}).Run(context.Background(), "true </dev/tty", "", 10*time.Second)
		confined, _ := f.Run(context.Background(), "true </dev/tty 2>&1", "", 10*time.Second)
		os.WriteFile(result, []byte(strings.TrimSpace(plain)+"|"+strings.TrimSpace(confined)), 0o644)
		return
	}
	master, err := os.OpenFile("/dev/ptmx", os.O_RDWR, 0)
	if err != nil {
		t.Skip("no pseudo-terminal:", err)
	}
	defer master.Close()
	n, err := unix.IoctlGetInt(int(master.Fd()), unix.TIOCGPTN)
	if err == nil {
		err = unix.IoctlSetPointerInt(int(master.Fd()), unix.TIOCSPTLCK, 0)
	}
	if err != nil {
		t.Skip("no pseudo-terminal:", err)
	}
	slave, err := os.OpenFile("/dev/pts/"+strconv.Itoa(n), os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		t.Skip("no pseudo-terminal:", err)
	}
	defer slave.Close()
	result := filepath.Join(t.TempDir(), "result")
	cmd := exec.Command(os.Args[0], "-test.run=^TestConfinedRunHasNoControllingTerminal$")
	cmd.Env = append(os.Environ(), helperTTY+"="+result)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = slave, slave, slave
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true, Ctty: 0}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() { cmd.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(30 * time.Second):
		cmd.Process.Kill()
		t.Fatal("the helper did not finish")
	}
	data, err := os.ReadFile(result)
	if err != nil {
		t.Fatalf("the helper left no result: %v", err)
	}
	got := string(data)
	if strings.HasPrefix(got, "skip ") {
		t.Skip(got)
	}
	plain, confined, _ := strings.Cut(got, "|")
	if plain != "exit 0" {
		t.Fatalf("outside the sandbox /dev/tty should open in this test: %q", got)
	}
	if !strings.HasPrefix(confined, "exit ") || strings.HasPrefix(confined, "exit 0") {
		t.Errorf("a confined run opened /dev/tty: %q", got)
	}
}
