package setup

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/user"
	"strings"
	"time"

	"github.com/smalik2811/quill/internal/quill"
	"github.com/smalik2811/quill/internal/version"
)

const (
	appliedConfig = stateDir + "/config.toml"
	oldConfig     = appliedConfig + ".old"
)

// UpgradePlan is everything an upgrade would do.
type UpgradePlan struct {
	From string // empty if the installed Quill is too old to say
	To   string
	// ConfigProblem is set if the applied keybindings do not work in the new version.
	ConfigProblem error

	changes []fileChange
	state   string // systemctl is-active, before the upgrade
}

type fileChange struct {
	path     string
	old, new []byte // old is nil for a file that does not exist yet
	mode     os.FileMode
}

// Version asks a Quill binary for its version. It returns "" if the binary is
// from before Quill had versions.
func Version(binary string) string {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, binary, "version").Output()
	v, ok := strings.CutPrefix(strings.TrimSpace(string(out)), "quill ")
	if err != nil || !ok {
		return ""
	}
	return v
}

// PlanUpgrade works out how to replace the installed Quill with source. It
// changes nothing.
func (i *Installer) PlanUpgrade(source string) (*UpgradePlan, error) {
	if !i.exists(binaryPath) || !i.exists(servicePath) {
		return nil, errNotInstalled
	}
	p := &UpgradePlan{From: i.versionOf(i.path(binaryPath)), To: version.Current, state: i.unitState("is-active", service)}
	if p.From != "" {
		if older, err := version.Less(p.To, p.From); err != nil {
			return nil, err
		} else if older {
			return nil, fmt.Errorf("version %s is installed, which is newer than this one (%s)", p.From, p.To)
		}
	}

	binary, err := os.ReadFile(source)
	if err != nil {
		return nil, err
	}
	if err := p.compare(i, binaryPath, binary, 0o755); err != nil {
		return nil, err
	}
	for _, f := range configFiles {
		if err := p.compare(i, f.path, f.content, 0o644); err != nil {
			return nil, err
		}
	}

	text, err := i.readAppliedConfig()
	if err != nil {
		return nil, err
	}
	p.ConfigProblem = quill.CheckConfig(text)
	return p, nil
}

func (p *UpgradePlan) compare(i *Installer, path string, content []byte, mode os.FileMode) error {
	old, err := os.ReadFile(i.path(path))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err != nil || !bytes.Equal(old, content) {
		p.changes = append(p.changes, fileChange{path, old, content, mode})
	}
	return nil
}

// readAppliedConfig returns "", which is a valid config, if none was applied.
func (i *Installer) readAppliedConfig() (string, error) {
	path := i.path(appliedConfig)
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	// The directory belongs to the service, so do not follow links as root.
	if !info.Mode().IsRegular() {
		return "", fmt.Errorf("%s is not a regular file", path)
	}
	data, err := os.ReadFile(path)
	return string(data), err
}

// UpToDate reports whether there is nothing to upgrade.
func (p *UpgradePlan) UpToDate() bool { return len(p.changes) == 0 }

func (p *UpgradePlan) changed(path string) bool {
	for _, c := range p.changes {
		if c.path == path {
			return true
		}
	}
	return false
}

// restarts reports whether the service gets restarted. One the user stopped stays stopped.
func (p *UpgradePlan) restarts() bool { return p.state != "inactive" }

// Describe prints the plan.
func (p *UpgradePlan) Describe(out io.Writer) {
	from := p.From
	if from == "" {
		from = "an early version without a number"
	}
	if from == p.To {
		fmt.Fprintf(out, "Installed: %s\nNew:       %s, a different build of the same version\n\nChanges:\n", from, p.To)
	} else {
		fmt.Fprintf(out, "Installed: %s\nNew:       %s\n\nChanges:\n", from, p.To)
	}
	for _, c := range p.changes {
		verb := "Replace"
		if c.old == nil {
			verb = "Add"
		}
		fmt.Fprintf(out, "  - %s %s\n", verb, c.path)
	}
	if p.restarts() {
		fmt.Fprintf(out, "  - Restart %s, and undo everything if it does not keep running\n", service)
	} else {
		fmt.Fprintf(out, "  - Leave %s stopped, as it is now\n", service)
	}
	fmt.Fprintln(out, "  - Update the bar widget for logged-in users who have it")
	if p.ConfigProblem == nil {
		fmt.Fprintln(out, "\nYour keybindings work with the new version and stay as they are.")
	} else {
		fmt.Fprintf(out, "\nYour keybindings do not work with the new version:\n  %s\n", strings.ReplaceAll(p.ConfigProblem.Error(), "\n", "\n  "))
	}
}

// Upgrade carries out the plan. If the keybindings have a problem, they are set
// aside and the defaults are used, so ask the user first. If anything fails,
// the previous version is put back.
func (i *Installer) Upgrade(p *UpgradePlan) error {
	if err := i.applyUpgrade(p); err != nil {
		i.logf("==> Upgrade failed; putting the previous version back")
		if undoErr := i.undoUpgrade(p); undoErr != nil {
			return fmt.Errorf("%w\nputting the previous version back also failed: %w", err, undoErr)
		}
		return fmt.Errorf("%w\nthe previous version is back in place", err)
	}

	// Extras, for which a failure is only a warning.
	if p.changed(sessionPath) {
		i.eachHyprlandUser("Granting access to Hyprland", func(u *user.User) error {
			return errors.Join(i.userctl(u, "daemon-reload"), i.userctl(u, "restart", session))
		})
	}
	i.eachHyprlandUser("Updating the bar widget", func(u *user.User) error {
		return i.widget(u, "install", "--only-update")
	})
	return nil
}

func (i *Installer) applyUpgrade(p *UpgradePlan) error {
	steps := []step{{"Replacing files", func() error {
		for _, c := range p.changes {
			if err := writeAtomic(i.path(c.path), bytes.NewReader(c.new), c.mode); err != nil {
				return err
			}
			i.logf("    %s", c.path)
		}
		return nil
	}}}
	if p.ConfigProblem != nil {
		steps = append(steps, step{"Setting your keybindings aside as " + oldConfig, func() error {
			return os.Rename(i.path(appliedConfig), i.path(oldConfig))
		}})
	}
	return i.runSteps(append(steps, i.activate(p)...))
}

// activate makes the system use the files now in place.
func (i *Installer) activate(p *UpgradePlan) []step {
	var steps []step
	if p.changed(sysusersPath) {
		steps = append(steps, step{"Updating system user " + serviceUser, i.command("systemd-sysusers", i.path(sysusersPath))})
	}
	if p.changed(udevPath) {
		steps = append(steps, step{"Applying device permissions", i.applyUdev})
	}
	if p.changed(servicePath) || p.changed(sessionPath) {
		steps = append(steps, step{"Reloading systemd", i.command("systemctl", "daemon-reload")})
	}
	if p.restarts() {
		steps = append(steps,
			step{"Restarting " + service, func() error { return i.startFresh("restart") }},
			step{"Checking that it keeps running", func() error {
				time.Sleep(i.settle)
				if state := i.unitState("is-active", service); state != "active" {
					return fmt.Errorf("%s is %s", service, state)
				}
				return nil
			}},
		)
	}
	return steps
}

func (i *Installer) undoUpgrade(p *UpgradePlan) error {
	var errs []error
	for _, c := range p.changes {
		if c.old == nil {
			errs = append(errs, i.remove(c.path))
		} else {
			errs = append(errs, writeAtomic(i.path(c.path), bytes.NewReader(c.old), c.mode))
		}
	}
	if p.ConfigProblem != nil && !i.exists(appliedConfig) {
		errs = append(errs, os.Rename(i.path(oldConfig), i.path(appliedConfig)))
	}
	for _, s := range i.activate(p) {
		errs = append(errs, i.runSteps([]step{s}))
	}
	return errors.Join(errs...)
}
