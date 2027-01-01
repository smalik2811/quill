package setup

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/user"
	"slices"
	"strings"

	"github.com/smalik2811/quill/internal/quill"
)

// ErrUnhealthy means Status has already explained what is wrong.
var ErrUnhealthy = errors.New("quill is not running normally")

// state is what Status finds on the system.
type state struct {
	binary       bool
	missingFiles int
	userExists   bool
	userHasInput bool
	service      string // systemctl is-active
	boot         string // systemctl is-enabled
	mode         string // contents of the mode file
	checkSession bool   // false under sudo, where there is no desktop session
	session      string
	hyprland     string // contents of the daemon's Hyprland state file
}

// ServiceActive reports whether the installed service is running.
func ServiceActive() bool { return unitState("is-active", service) == "active" }

type check struct {
	name, detail string
	ok           bool
	fix          string // command or advice, shown when set
}

// Status describes the installation in plain words. It returns ErrUnhealthy if
// Quill is not running normally. self is how the user invoked this program.
func Status(out io.Writer, self string) error {
	return gatherState().render(out, self)
}

func gatherState() state {
	exists := func(p string) bool { _, err := os.Stat(p); return err == nil }

	s := state{
		binary:       exists(binaryPath),
		service:      unitState("is-active", service),
		boot:         unitState("is-enabled", service),
		checkSession: os.Geteuid() != 0,
	}
	for _, f := range configFiles {
		if !exists(f.path) {
			s.missingFiles++
		}
	}
	if u, err := user.Lookup(serviceUser); err == nil {
		s.userExists = true
		if input, err := user.LookupGroup("input"); err == nil {
			groups, _ := u.GroupIds()
			s.userHasInput = slices.Contains(groups, input.Gid)
		}
	}
	if data, err := os.ReadFile(quill.ModeFilePath); err == nil {
		s.mode = strings.TrimSpace(string(data))
	}
	if data, err := os.ReadFile(quill.HyprlandFilePath); err == nil {
		s.hyprland = strings.TrimSpace(string(data))
	}
	if s.checkSession {
		s.session = unitState("--user", "is-active", session)
	}
	return s
}

// installed ignores the system user, which a normal uninstall keeps.
func (s state) installed() bool {
	return s.binary || s.missingFiles < len(configFiles)
}

// complete reports whether nothing needs repair.
func (s state) complete() bool {
	return s.binary && s.missingFiles == 0 && s.userExists && s.userHasInput
}

func (s state) render(out io.Writer, self string) error {
	if !s.installed() {
		fmt.Fprintf(out, "Quill is not installed.\n\nTo install it, run:\n  sudo %s install\n", self)
		return ErrUnhealthy
	}

	checks := s.checks(self)
	healthy := !slices.ContainsFunc(checks, func(c check) bool { return !c.ok })
	fmt.Fprintf(out, "%s\n\n", s.headline(healthy))

	for _, c := range checks {
		mark := "✓"
		if !c.ok {
			mark = "✗"
		}
		fmt.Fprintf(out, "  %s %-16s %s\n", mark, c.name, c.detail)
		if c.fix != "" {
			fmt.Fprintf(out, "      → %s\n", c.fix)
		}
	}
	if !healthy {
		return ErrUnhealthy
	}
	return nil
}

func (s state) headline(healthy bool) string {
	switch {
	case s.service == "inactive":
		return "Quill is stopped."
	case s.service == "failed":
		return "Quill has stopped, because it kept crashing. Your keyboard types normally without it."
	case s.service != "active":
		return "Quill is not working."
	case !healthy:
		return "Quill is running, but something needs attention."
	case s.mode == "keyboard" || s.mode == "pointer":
		return "Quill is running, in " + s.mode + " mode."
	case s.mode == "off":
		return "Quill is running, and waiting for a keyboard."
	default:
		return "Quill is running."
	}
}

func (s state) checks(self string) []check {
	install := check{name: "Installation", detail: "complete", ok: true}
	if !s.complete() {
		install = check{
			name:   "Installation",
			detail: "incomplete",
			fix:    "Repair it with: sudo " + self + " install",
		}
	}

	svc := check{name: "Service", ok: s.service == "active"}
	switch s.service {
	case "active":
		svc.detail = "running"
	case "inactive":
		svc.detail = "stopped"
		svc.fix = "Start it with: sudo " + self + " start"
	case "failed":
		svc.detail = "stopped after repeated crashes"
		svc.fix = "Try again with: sudo " + self + " start\n      → If it keeps happening, get a report to share with: " + self + " report"
	case "activating":
		svc.detail = "failing to start, and retrying"
		svc.fix = "See why with: journalctl -u " + service + " -n 20"
	default:
		svc.detail = s.service
		svc.fix = "See why with: journalctl -u " + service + " -n 20"
	}

	boot := check{name: "Start at boot", detail: "on", ok: true}
	if s.boot != "enabled" {
		// A choice the user may have made, so not a fault.
		boot.detail = "off"
		boot.fix = "Turn it on with: sudo systemctl enable " + service
	}

	checks := []check{install, svc, boot}
	if s.checkSession {
		access := check{name: "Hyprland", detail: "connected", ok: true}
		const effect = ", so the pointer won't slow down near screen edges"
		switch {
		case s.session != "active":
			access.ok = false
			access.detail = "not set up for this session" + effect
			access.fix = "Log out and back in, or run: systemctl --user restart " + session
		case s.service == "active" && s.hyprland != quill.HyprlandConnected:
			access.ok = false
			access.detail = "not connected" + effect
			access.fix = "Try: systemctl --user restart " + session
		case s.service != "active":
			access.detail = "ready"
		}
		checks = append(checks, access)
	}
	return checks
}

// unitState returns systemctl's one-word answer; it exits non-zero for "inactive".
func unitState(args ...string) string {
	out, _ := exec.Command("systemctl", args...).Output()
	if s := strings.TrimSpace(string(out)); s != "" {
		return s
	}
	return "unknown"
}
