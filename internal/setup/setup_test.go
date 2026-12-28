package setup

import (
	"errors"
	"io"
	"net"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func newTestInstaller(t *testing.T) (*Installer, *[]string) {
	t.Helper()
	var calls []string
	return &Installer{
		Out:  io.Discard,
		root: t.TempDir(),
		run: func(name string, args ...string) error {
			calls = append(calls, name+" "+strings.Join(args, " "))
			return nil
		},
		runAs:     func(*user.User, ...string) (string, error) { return "", nil },
		unitState: func(...string) string { return "active" },
		versionOf: func(string) string { return "" },
	}, &calls
}

func writeSource(t *testing.T, content string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "quill")
	if err := os.WriteFile(p, []byte(content), 0o700); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestInstall_WritesFilesAndCanBeRepeated(t *testing.T) {
	i, calls := newTestInstaller(t)
	for _, version := range []string{"v1", "v2"} {
		if err := i.Install(writeSource(t, version)); err != nil {
			t.Fatal(err)
		}
		got, err := os.ReadFile(i.path(binaryPath))
		if err != nil || string(got) != version {
			t.Errorf("binary = %q, %v; want %q", got, err, version)
		}
	}

	info, _ := os.Stat(i.path(binaryPath))
	if info.Mode().Perm() != 0o755 {
		t.Errorf("binary mode = %v, want 0755", info.Mode().Perm())
	}
	for _, f := range configFiles {
		info, err := os.Stat(i.path(f.path))
		if err != nil {
			t.Error(err)
		} else if info.Mode().Perm() != 0o644 {
			t.Errorf("%s mode = %v, want 0644", f.path, info.Mode().Perm())
		}
	}
	if leftovers, _ := filepath.Glob(i.path("/usr/local/bin/.quill-*")); len(leftovers) > 0 {
		t.Errorf("temporary files left behind: %q", leftovers)
	}

	// The user must exist before udev resolves GROUP="quill" and before the service starts.
	order := []string{"systemd-sysusers", "udevadm control", "systemctl restart quill.service"}
	last := -1
	for _, prefix := range order {
		at := slices.IndexFunc(*calls, func(c string) bool { return strings.HasPrefix(c, prefix) })
		if at <= last {
			t.Errorf("%q ran at %d, want after %d: %q", prefix, at, last, *calls)
		}
		last = at
	}
}

func TestInstall_FromInstalledBinaryKeepsIt(t *testing.T) {
	i, _ := newTestInstaller(t)
	if err := i.Install(writeSource(t, "v1")); err != nil {
		t.Fatal(err)
	}
	if err := i.Install(i.path(binaryPath)); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(i.path(binaryPath)); string(got) != "v1" {
		t.Errorf("binary = %q, want v1", got)
	}
}

func TestInstall_StopsAtFirstFailure(t *testing.T) {
	i, _ := newTestInstaller(t)
	boom := errors.New("boom")
	i.run = func(name string, args ...string) error {
		if name == "systemd-sysusers" {
			return boom
		}
		t.Errorf("%s ran after a failed step", name)
		return nil
	}
	if err := i.Install(writeSource(t, "v1")); !errors.Is(err, boom) {
		t.Errorf("err = %v, want boom", err)
	}
}

func TestUninstall_RemovesFiles(t *testing.T) {
	i, _ := newTestInstaller(t)
	if err := i.Install(writeSource(t, "v1")); err != nil {
		t.Fatal(err)
	}
	for range 2 { // the second run finds nothing to do
		if err := i.Uninstall(false); err != nil {
			t.Fatal(err)
		}
	}
	for _, f := range append([]configFile{{path: binaryPath}}, configFiles...) {
		if i.exists(f.path) {
			t.Errorf("%s still exists", f.path)
		}
	}
}

func TestConfigUsesInstalledPaths(t *testing.T) {
	for _, f := range configFiles {
		for line := range strings.Lines(string(f.content)) {
			if cmd, ok := strings.CutPrefix(line, "ExecSt"); ok && !strings.HasPrefix(cmd, "opPost=") && !strings.Contains(cmd, "="+binaryPath+" ") {
				t.Errorf("%s: %q does not run %s", f.path, strings.TrimSpace(line), binaryPath)
			}
		}
	}
}

func TestSessionACLs_GrantAndRevoke(t *testing.T) {
	if _, err := exec.LookPath("setfacl"); err != nil {
		t.Skip("setfacl not installed")
	}
	if _, err := user.Lookup("nobody"); err != nil {
		t.Skip("no nobody user")
	}
	dir := t.TempDir()
	if sessionACLs(dir) != nil {
		t.Error("no Hyprland: want no ACLs")
	}

	instance := filepath.Join(dir, "hypr", "sig")
	if err := os.MkdirAll(instance, 0o700); err != nil {
		t.Fatal(err)
	}
	sock := filepath.Join(instance, ".socket.sock")
	l, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()

	acls := sessionACLs(dir)
	if len(acls) != 4 {
		t.Fatalf("got %d ACLs, want 4: %v", len(acls), acls)
	}
	if err := grant(acls, "nobody"); err != nil {
		t.Skipf("filesystem does not support ACLs: %v", err)
	}
	var paths []string
	for _, acl := range acls {
		paths = append(paths, acl.path)
		out, err := exec.Command("getfacl", "-p", acl.path).CombinedOutput()
		if err != nil {
			t.Fatal(err)
		}
		for _, line := range strings.Split(string(out), "\n") {
			if strings.HasPrefix(line, "user:nobody:") && strings.Contains(line, "#effective") {
				t.Errorf("%s: access is masked: %s", acl.path, line)
			}
		}
		if !strings.Contains(string(out), "user:nobody:") {
			t.Errorf("%s: no entry granted", acl.path)
		}
	}
	if err := revoke(paths, "nobody"); err != nil {
		t.Fatal(err)
	}
	out, _ := exec.Command("getfacl", append([]string{"-p"}, paths...)...).Output()
	if strings.Contains(string(out), "user:nobody:") {
		t.Errorf("entries left after revoke:\n%s", out)
	}
}

func TestStartStop(t *testing.T) {
	i, calls := newTestInstaller(t)
	for _, do := range []func() error{i.Start, i.Stop} {
		if err := do(); !errors.Is(err, errNotInstalled) {
			t.Errorf("before install: err = %v, want errNotInstalled", err)
		}
	}
	if err := i.Install(writeSource(t, "v1")); err != nil {
		t.Fatal(err)
	}

	*calls = nil
	if err := errors.Join(i.Start(), i.Stop()); err != nil {
		t.Fatal(err)
	}
	want := []string{"systemctl reset-failed quill.service", "systemctl start quill.service", "systemctl stop quill.service"}
	if !slices.Equal(*calls, want) {
		t.Errorf("calls = %q, want %q", *calls, want)
	}
}
