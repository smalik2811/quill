package setup

import (
	"errors"
	"strings"
	"testing"
)

func TestStatus_Render(t *testing.T) {
	good := state{
		binary: true, userExists: true, userHasInput: true,
		service: "active", boot: "enabled", mode: "pointer",
		checkSession: true, session: "active", hyprland: "connected",
	}
	with := func(change func(*state)) state {
		s := good
		change(&s)
		return s
	}

	tests := []struct {
		name    string
		state   state
		healthy bool
		want    []string
		notWant []string
	}{
		{"healthy", good, true, []string{"running, in pointer mode"}, []string{"✗", "→"}},
		{"not installed", state{missingFiles: len(configFiles), service: "inactive", checkSession: true}, false,
			[]string{"Quill is not installed.", "sudo quill install"}, []string{"✗", "journalctl", "/etc/"}},
		{"uninstalled but user kept", state{missingFiles: len(configFiles), userExists: true, userHasInput: true}, false,
			[]string{"Quill is not installed."}, nil},
		{"stopped", with(func(s *state) { s.service = "inactive"; s.mode = "off" }), false,
			[]string{"Quill is stopped.", "sudo quill start"}, []string{"journalctl"}},
		{"crash looping", with(func(s *state) { s.service = "activating" }), false,
			[]string{"Quill is not working.", "journalctl"}, nil},
		{"gave up after crashes", with(func(s *state) { s.service = "failed"; s.mode = "off" }), false,
			[]string{"kept crashing", "sudo quill start", "quill report"}, []string{"journalctl"}},
		{"incomplete", with(func(s *state) { s.missingFiles = 1 }), false,
			[]string{"needs attention", "Repair it with: sudo quill install"}, nil},
		{"no session access", with(func(s *state) { s.session = "inactive" }), false,
			[]string{"needs attention", "Log out and back in"}, nil},
		{"access granted but not connected", with(func(s *state) { s.hyprland = "not connected" }), false,
			[]string{"needs attention", "✗ Hyprland"}, nil},
		{"under sudo", with(func(s *state) { s.checkSession = false; s.session = "" }), true,
			nil, []string{"Hyprland"}},
		{"not at boot is a choice", with(func(s *state) { s.boot = "disabled" }), true,
			[]string{"Start at boot    off"}, []string{"✗"}},
		{"no keyboard", with(func(s *state) { s.mode = "off" }), true, []string{"waiting for a keyboard"}, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var out strings.Builder
			err := tt.state.render(&out, "quill")
			if healthy := !errors.Is(err, ErrUnhealthy); healthy != tt.healthy {
				t.Errorf("healthy = %v, want %v", healthy, tt.healthy)
			}
			for _, w := range tt.want {
				if !strings.Contains(out.String(), w) {
					t.Errorf("missing %q", w)
				}
			}
			for _, w := range tt.notWant {
				if strings.Contains(out.String(), w) {
					t.Errorf("unexpected %q", w)
				}
			}
			t.Logf("\n%s", out.String())
		})
	}
}
