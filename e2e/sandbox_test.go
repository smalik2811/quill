package e2e

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"unsafe"
)

// hostNamespace tells the sandboxed process which mounts it must not touch.
const hostNamespace = "QUILL_E2E_HOST_NAMESPACE"

const mountNamespace = "/proc/self/ns/mnt"

// runInSandbox runs the calling test again in a process with its own mounts and
// process IDs. When that process ends, the kernel ends everything it started.
func runInSandbox(t *testing.T) {
	t.Helper()
	host, err := os.Readlink(mountNamespace)
	if err != nil {
		t.Fatal(err)
	}
	args := []string{"-test.run=^" + t.Name() + "$", "-e2e", "-quill=" + *quillBinary}
	if testing.Verbose() {
		args = append(args, "-test.v")
	}
	cmd := exec.Command(os.Args[0], args...)
	// No desktop session variables: they would lead Quill to the real Hyprland or Sway.
	cmd.Env = []string{"PATH=/usr/bin:/bin", hostNamespace + "=" + host}
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	cmd.SysProcAttr = &syscall.SysProcAttr{
		Unshareflags: syscall.CLONE_NEWNS,
		Cloneflags:   syscall.CLONE_NEWPID,
		Pdeathsig:    syscall.SIGKILL,
	}
	runtime.LockOSThread() // Pdeathsig follows the thread
	defer runtime.UnlockOSThread()
	if err := cmd.Run(); err != nil {
		t.Fatalf("sandboxed test: %v", err)
	}
}

// enterSandbox hides the real keyboards, the desktop session and the installed
// Quill. After this, /dev/input is empty except for what the test puts there.
func enterSandbox(t *testing.T) {
	t.Helper()
	current, err := os.Readlink(mountNamespace)
	if err != nil {
		t.Fatal(err)
	}
	if current == os.Getenv(hostNamespace) {
		t.Fatal("not in a separate mount namespace; refusing to touch the real one")
	}
	if err := syscall.Mount("none", "/", "", syscall.MS_REC|syscall.MS_PRIVATE, ""); err != nil {
		t.Fatalf("cannot make mounts private: %v", err)
	}
	if err := syscall.Mount("proc", "/proc", "proc", 0, ""); err != nil {
		t.Fatalf("cannot mount /proc: %v", err)
	}
	for _, dir := range []string{"/dev/input", "/run", "/var/lib"} {
		if err := syscall.Mount("tmpfs", dir, "tmpfs", 0, "mode=755"); err != nil {
			t.Fatalf("cannot hide %s: %v", dir, err)
		}
	}
	if entries, err := os.ReadDir("/dev/input"); err != nil || len(entries) != 0 {
		t.Fatalf("/dev/input is not empty: %v, %v", entries, err)
	}
}

// uinputDevices returns the virtual input devices a process has created, by
// their name in /sys/class/input. Asking the process's own file descriptors is
// the only sure way to tell them from those of an installed Quill, which look
// the same; grabbing one of those would block the user's keyboard or pointer.
func uinputDevices(pid int) ([]string, error) {
	const (
		sysPidfdOpen  = 434
		sysPidfdGetfd = 438
		nameSize      = 64
		getSysname    = 2<<30 | nameSize<<16 | 'U'<<8 | 44 // UI_GET_SYSNAME
	)
	fdDir := fmt.Sprintf("/proc/%d/fd", pid)
	entries, err := os.ReadDir(fdDir)
	if err != nil {
		return nil, err
	}
	pidfd, _, errno := syscall.Syscall(sysPidfdOpen, uintptr(pid), 0, 0)
	if errno != 0 {
		return nil, fmt.Errorf("pidfd_open: %w", errno)
	}
	defer syscall.Close(int(pidfd))

	var names []string
	for _, e := range entries {
		if target, _ := os.Readlink(filepath.Join(fdDir, e.Name())); target != "/dev/uinput" {
			continue
		}
		fd, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		dup, _, errno := syscall.Syscall(sysPidfdGetfd, pidfd, uintptr(fd), 0)
		if errno == syscall.EBADF {
			continue // closed in the meantime
		}
		if errno != 0 {
			return nil, fmt.Errorf("pidfd_getfd: %w", errno)
		}
		var name [nameSize]byte
		_, _, errno = syscall.Syscall(syscall.SYS_IOCTL, dup, getSysname, uintptr(unsafe.Pointer(&name[0])))
		syscall.Close(int(dup))
		if errno != 0 {
			continue // opened, but no device created yet
		}
		names = append(names, strings.TrimRight(string(name[:]), "\x00"))
	}
	return names, nil
}

func deviceName(sysname string) string {
	data, _ := os.ReadFile(filepath.Join("/sys/class/input", sysname, "name"))
	return strings.TrimSpace(string(data))
}

// makeNode creates a device file for an input device, as udev does for real ones.
func makeNode(sysname, dir string) (string, error) {
	devs, _ := filepath.Glob(filepath.Join("/sys/class/input", sysname, "event*", "dev"))
	if len(devs) != 1 {
		return "", fmt.Errorf("%s has %d event devices", sysname, len(devs))
	}
	data, err := os.ReadFile(devs[0])
	if err != nil {
		return "", err
	}
	var major, minor int
	if _, err := fmt.Sscanf(string(data), "%d:%d", &major, &minor); err != nil {
		return "", err
	}
	node := filepath.Join(dir, filepath.Base(filepath.Dir(devs[0])))
	// The kernel's encoding of device numbers.
	dev := minor&0xff | major<<8 | (minor&^0xff)<<12
	if err := syscall.Mknod(node, syscall.S_IFCHR|0o600, dev); err != nil && !errors.Is(err, os.ErrExist) {
		return "", fmt.Errorf("mknod %s: %w", node, err)
	}
	return node, nil
}
