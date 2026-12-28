// Package setup installs and removes Quill as a system service.
package setup

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/smalik2811/quill/packaging"
)

const (
	serviceUser = "quill"
	service     = "quill.service"
	session     = "quill-session.service"

	binaryPath   = "/usr/local/bin/quill"
	sysusersPath = "/etc/sysusers.d/quill.conf"
	udevPath     = "/etc/udev/rules.d/99-quill.rules"
	modulesPath  = "/etc/modules-load.d/quill.conf"
	servicePath  = "/etc/systemd/system/" + service
	sessionPath  = "/etc/systemd/user/" + session
	stateDir     = "/var/lib/quill"
	runtimeDir   = "/run/quill"
	runUserDir   = "/run/user"
	uinputPath   = "/dev/uinput"

	// First UID for human accounts on mainstream distributions.
	firstHumanUID = 1000
)

type configFile struct {
	path    string
	content []byte
}

var configFiles = []configFile{
	{sysusersPath, packaging.Sysusers},
	{modulesPath, packaging.ModulesLoad},
	{udevPath, packaging.UdevRules},
	{servicePath, packaging.Service},
	{sessionPath, packaging.SessionService},
}

// Installer changes the system. The unexported fields exist so tests can redirect it.
type Installer struct {
	Out io.Writer
	// Widget controls whether Install adds the bar widget for logged-in users.
	Widget bool

	root  string
	run   func(name string, args ...string) error
	runAs func(u *user.User, args ...string) (string, error)

	unitState func(args ...string) string
	versionOf func(binary string) string
	// settle is how long an upgraded service must keep running. It is shorter
	// than the unit's RestartSec, so that a crash is not hidden by a restart.
	settle time.Duration
}

func New(out io.Writer) *Installer {
	return &Installer{Out: out, Widget: true, run: runCommand, runAs: runInUserSession,
		unitState: unitState, versionOf: Version, settle: 1500 * time.Millisecond}
}

// runInUserSession runs a command as u through their systemd instance, which
// gives it their desktop's environment and none of root's.
func runInUserSession(u *user.User, args ...string) (string, error) {
	full := append([]string{
		"-u", u.Username, "--", "env", "XDG_RUNTIME_DIR=" + runUserDir + "/" + u.Uid,
		"systemd-run", "--user", "--pipe", "--wait", "--collect", "--quiet", "--property=RuntimeMaxSec=30",
	}, args...)
	out, err := exec.Command("runuser", full...).CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

func isHuman(u *user.User) bool {
	uid, err := strconv.Atoi(u.Uid)
	return err == nil && uid >= firstHumanUID
}

func runCommand(name string, args ...string) error {
	out, err := exec.Command(name, args...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("%s %s: %w: %s", name, strings.Join(args, " "), err, strings.TrimSpace(string(out)))
	}
	return nil
}

func (i *Installer) path(p string) string { return filepath.Join(i.root, p) }

func (i *Installer) logf(format string, args ...any) {
	fmt.Fprintf(i.Out, format+"\n", args...)
}

type step struct {
	name string
	do   func() error
}

func (i *Installer) runSteps(steps []step) error {
	for _, s := range steps {
		i.logf("==> %s", s.name)
		if err := s.do(); err != nil {
			return fmt.Errorf("%s: %w", s.name, err)
		}
	}
	return nil
}

func (i *Installer) command(name string, args ...string) func() error {
	return func() error { return i.run(name, args...) }
}

// CheckPrerequisites reports why Quill cannot be installed on this machine.
func CheckPrerequisites() error {
	for _, tool := range []string{"systemd-sysusers", "udevadm", "modprobe", "setfacl"} {
		if _, err := exec.LookPath(tool); err != nil {
			return fmt.Errorf("%s not found; install the package that provides it (setfacl is in \"acl\")", tool)
		}
	}
	// sysusers would silently reuse a person's account that has our name.
	if u, err := user.Lookup(serviceUser); err == nil {
		if isHuman(u) {
			return fmt.Errorf("a regular user account named %q (uid %s) already exists", serviceUser, u.Uid)
		}
	}
	return nil
}

func RequireRoot(command string) error {
	if _, err := os.Stat("/run/systemd/system"); err != nil {
		return errors.New("this system is not running systemd")
	}
	if os.Geteuid() != 0 {
		return fmt.Errorf("this needs root; run: sudo %s %s", os.Args[0], command)
	}
	return nil
}

// Install is safe to run again, for example to upgrade.
func (i *Installer) Install(sourceBinary string) error {
	err := i.runSteps([]step{
		{"Installing " + binaryPath, func() error { return i.installBinary(sourceBinary) }},
		{"Writing configuration", i.writeConfig},
		{"Creating system user " + serviceUser, i.command("systemd-sysusers", i.path(sysusersPath))},
		{"Loading the uinput module", i.command("modprobe", "uinput")},
		{"Applying device permissions", i.applyUdev},
		{"Reloading systemd", i.command("systemctl", "daemon-reload")},
		{"Enabling " + session + " for all users", i.command("systemctl", "--global", "enable", session)},
		{"Enabling " + service, i.command("systemctl", "enable", service)},
		{"Starting " + service, func() error { return i.startFresh("restart") }},
	})
	if err != nil {
		return err
	}

	i.eachHyprlandUser("Granting access to Hyprland", func(u *user.User) error {
		if err := i.userctl(u, "daemon-reload"); err != nil {
			return err
		}
		return i.userctl(u, "restart", session)
	})
	if i.Widget {
		i.eachHyprlandUser("Setting up the bar widget", func(u *user.User) error {
			return i.widget(u, "install", "--only-if-new")
		})
	}
	return nil
}

// Uninstall removes everything Install added. The system user and state are
// kept unless purge is set.
func (i *Installer) Uninstall(purge bool) error {
	if i.exists(binaryPath) {
		i.eachHyprlandUser("Removing the bar widget", func(u *user.User) error {
			return i.widget(u, "remove")
		})
	}
	i.eachHyprlandUser("Revoking access to Hyprland", func(u *user.User) error {
		return i.userctl(u, "stop", session)
	})

	var errs []error
	attempt := func(name string, do func() error) {
		if err := i.runSteps([]step{{name, do}}); err != nil {
			errs = append(errs, err)
		}
	}

	if i.exists(servicePath) {
		attempt("Stopping "+service, i.command("systemctl", "disable", "--now", service))
	}
	if i.exists(sessionPath) {
		attempt("Disabling "+session, i.command("systemctl", "--global", "disable", session))
	}
	attempt("Removing files", func() error {
		var errs []error
		for _, f := range configFiles {
			errs = append(errs, i.remove(f.path))
		}
		return errors.Join(append(errs, i.remove(binaryPath), os.RemoveAll(i.path(runtimeDir)))...)
	})
	attempt("Reloading systemd", i.command("systemctl", "daemon-reload"))
	attempt("Restoring device permissions", func() error {
		// udev does not undo a removed rule; reset, then let other rules reapply.
		if dev := i.path(uinputPath); i.exists(uinputPath) {
			if err := errors.Join(os.Chown(dev, 0, 0), os.Chmod(dev, 0o600)); err != nil {
				return err
			}
		}
		return i.applyUdev()
	})
	if purge {
		attempt("Deleting "+stateDir, func() error { return os.RemoveAll(i.path(stateDir)) })
		if _, err := user.Lookup(serviceUser); err == nil {
			attempt("Deleting system user "+serviceUser, i.command("userdel", serviceUser))
		}
	}
	return errors.Join(errs...)
}

var errNotInstalled = errors.New("quill is not installed; run: sudo quill install")

// Start starts the installed service.
func (i *Installer) Start() error {
	if !i.exists(servicePath) {
		return errNotInstalled
	}
	return i.startFresh("start")
}

// startFresh also starts a service that systemd gave up on after repeated crashes.
func (i *Installer) startFresh(action string) error {
	// Fails when there is nothing to reset, which is fine.
	_ = i.run("systemctl", "reset-failed", service)
	return i.run("systemctl", action, service)
}

// Stop stops the service until the next boot or Start.
func (i *Installer) Stop() error { return i.control("stop") }

func (i *Installer) control(action string) error {
	if !i.exists(servicePath) {
		return errNotInstalled
	}
	return i.run("systemctl", action, service)
}

func (i *Installer) installBinary(source string) error {
	dest := i.path(binaryPath)
	if a, err := os.Stat(source); err != nil {
		return err
	} else if b, err := os.Stat(dest); err == nil && os.SameFile(a, b) {
		return nil
	}

	src, err := os.Open(source)
	if err != nil {
		return err
	}
	defer src.Close()
	return writeAtomic(dest, src, 0o755)
}

func (i *Installer) writeConfig() error {
	for _, f := range configFiles {
		if err := writeAtomic(i.path(f.path), strings.NewReader(string(f.content)), 0o644); err != nil {
			return err
		}
		i.logf("    %s", f.path)
	}
	return nil
}

// writeAtomic replaces dest by rename, which also works while the old binary is running.
func writeAtomic(dest string, content io.Reader, mode os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(dest), ".quill-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())

	_, copyErr := io.Copy(tmp, content)
	if err := errors.Join(copyErr, tmp.Chmod(mode), tmp.Close()); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), dest)
}

func (i *Installer) applyUdev() error {
	if err := i.run("udevadm", "control", "--reload"); err != nil {
		return err
	}
	return i.run("udevadm", "trigger", "--settle", "--subsystem-match=misc", "--sysname-match=uinput")
}

// eachHyprlandUser acts on desktop sessions that are already running. Failure is
// only a warning: the daemon works without these extras.
func (i *Installer) eachHyprlandUser(what string, do func(*user.User) error) {
	dirs, _ := filepath.Glob(i.path(runUserDir + "/*/hypr"))
	for _, dir := range dirs {
		u, err := user.LookupId(filepath.Base(filepath.Dir(dir)))
		if err != nil || !isHuman(u) {
			continue
		}
		i.logf("==> %s for %s", what, u.Username)
		if err := do(u); err != nil {
			i.logf("    warning: %v", err)
		}
	}
}

func (i *Installer) userctl(u *user.User, args ...string) error {
	err := i.run("systemctl", append([]string{"--user", "--machine=" + u.Username + "@.host"}, args...)...)
	if err != nil {
		return fmt.Errorf("%w (logging out and back in may be needed)", err)
	}
	return nil
}

// widget runs `quill widget` as u, because it changes files in their home.
func (i *Installer) widget(u *user.User, args ...string) error {
	out, err := i.runAs(u, append([]string{binaryPath, "widget"}, args...)...)
	if err != nil {
		return fmt.Errorf("%w: %s", err, out)
	}
	for line := range strings.Lines(out) {
		i.logf("    %s", strings.TrimSpace(line))
	}
	return nil
}

func (i *Installer) exists(p string) bool {
	_, err := os.Lstat(i.path(p))
	return err == nil
}

func (i *Installer) remove(p string) error {
	err := os.Remove(i.path(p))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}
