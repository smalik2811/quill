package quill

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/holoplot/go-evdev"
)

func TestStateFile_OverwritesInPlace(t *testing.T) {
	m := &stateFile{path: filepath.Join(t.TempDir(), "quill", "mode")}
	var first os.FileInfo
	for _, mode := range []string{"keyboard", "pointer", modeOff, "not connected", "keyboard"} {
		if err := m.write(mode); err != nil {
			t.Fatal(err)
		}
		data, err := os.ReadFile(m.path)
		if err != nil || strings.TrimSpace(string(data)) != mode {
			t.Errorf("read %q, %v; want %q", data, err, mode)
		}
		info, _ := os.Stat(m.path)
		if first == nil {
			first = info
		} else if !os.SameFile(first, info) || info.Size() != first.Size() {
			t.Error("file was replaced or resized; watchers may miss the change")
		}
	}
}

func TestRouter_ReportsModeChanges(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newTestRouter()
		defer r.stop()
		var modes []string
		r.onTargetChange = func(target routeTarget) { modes = append(modes, target.modeName()) }
		capsLock := func() {
			r.route(in(evdev.KEY_CAPSLOCK, evPress))
			r.route(in(evdev.KEY_CAPSLOCK, evRelease))
		}
		expect := func(when string, want ...string) {
			t.Helper()
			synctest.Wait()
			r.mu.Lock()
			defer r.mu.Unlock()
			if !slices.Equal(modes, want) {
				t.Errorf("%s: modes = %q, want %q", when, modes, want)
			}
		}

		capsLock()
		capsLock()
		expect("toggled twice", "pointer", "keyboard")

		// Activity restarts the timeout; then it must fire with no further input.
		capsLock()
		time.Sleep(defaultBindings.timeout - time.Second)
		r.route(in(evdev.KEY_1, evPress))
		time.Sleep(defaultBindings.timeout - time.Second)
		expect("still active", "pointer", "keyboard", "pointer")
		time.Sleep(time.Second)
		expect("idle", "pointer", "keyboard", "pointer", "keyboard")
	})
}
