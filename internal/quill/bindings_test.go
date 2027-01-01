package quill

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/holoplot/go-evdev"
)

func TestDefaultConfig_KeepsBuiltInKeys(t *testing.T) {
	want := map[evdev.EvCode]evdev.EvCode{
		evdev.KEY_H: evdev.KEY_H, evdev.KEY_J: evdev.KEY_J, evdev.KEY_K: evdev.KEY_K, evdev.KEY_L: evdev.KEY_L,
		evdev.KEY_A: evdev.KEY_A, evdev.KEY_S: evdev.KEY_S, evdev.KEY_Z: evdev.KEY_Z,
		evdev.KEY_N: evdev.KEY_N, evdev.KEY_E: evdev.KEY_N, evdev.KEY_M: evdev.KEY_M, evdev.KEY_R: evdev.KEY_M,
		evdev.KEY_Q: evdev.KEY_Q, evdev.KEY_W: evdev.KEY_W,
	}
	if len(defaultBindings.pointer) != len(want) {
		t.Errorf("got %d bindings, want %d", len(defaultBindings.pointer), len(want))
	}
	for key, action := range want {
		if defaultBindings.pointer[key] != action {
			t.Errorf("%s does the wrong thing", keyName(key))
		}
	}
	if len(defaultBindings.toggle) != 1 || !defaultBindings.toggle[evdev.KEY_CAPSLOCK] {
		t.Error("toggle is not capslock")
	}
	// The file documents every action.
	set, err := decodeConfig(DefaultConfig)
	if err != nil {
		t.Fatal(err)
	}
	if len(set.keys) != len(actions) || set.timeout == nil || *set.timeout != 10*time.Second {
		t.Errorf("default file sets %d of %d actions, timeout %v", len(set.keys), len(actions), set.timeout)
	}
	// Every action must exist in the pointer code.
	for _, a := range actions[1:] {
		_, handled := keyToEventHandler[a.code]
		if _, mode := evKeyToMode[a.code]; !handled && !mode {
			t.Errorf("%s is not handled by the pointer", a.name)
		}
	}
}

func TestParseBindings_Errors(t *testing.T) {
	for name, tt := range map[string]struct{ text, want string }{
		"syntax":            {"[move]\nleft = [", "line "},
		"unknown setting":   {"[move]\nlefft = [\"h\"]", "move.lefft: there is no such setting"},
		"unknown key":       {"[move]\nleft = [\"hh\"]", `unknown key "hh"`},
		"wrong type":        {"[move]\nleft = 5", "must be a list of keys"},
		"duplicate":         {"[click]\nleft = [\"x\"]\nright = [\"x\"]", `"x" is used twice: for click.left and for click.right`},
		"clashes default":   {"[click]\nleft = [\"h\"]", "its default"},
		"no toggle":         {"toggle = []", "needs a key"},
		"letter as toggle":  {"toggle = [\"t\"]", "stop working"},
		"modifier as click": {"[click]\nleft = [\"leftshift\"]", "shortcuts need it"},
		"negative timeout":  {"timeout = -1", "0 for never"},
		"text timeout":      {"timeout = \"off\"", "0 for never"},
		"huge timeout":      {"timeout = 999999999999", "up to 3600"},
		"timeout too low":   {"[click]\nleft = [\"f\"]\ntimeout = 5", "above the first [section]"},
		"toggle also moves": {"toggle = [\"f13\"]\n[move]\nleft = [\"f13\"]", "used twice"},
	} {
		err := CheckConfig(tt.text)
		if err == nil || !strings.Contains(err.Error(), tt.want) {
			t.Errorf("%s: err = %v, want it to mention %q", name, err, tt.want)
		}
	}
	for _, ok := range []string{"", DefaultConfig, "toggle = \"rightalt\"", "[move]\nleft = [\"h\", \"Left\", \";\"]", "[click]\nmiddle = [\"space\"]"} {
		if err := CheckConfig(ok); err != nil {
			t.Errorf("%q: %v", ok, err)
		}
	}
}

func useBindings(t *testing.T, r *testRouter, text string) {
	t.Helper()
	b, err := parseBindings(text)
	if err != nil {
		t.Fatal(err)
	}
	r.router.currentBindings = func() *bindings { return b }
}

func TestRouter_CustomBindings(t *testing.T) {
	r := newTestRouter()
	useBindings(t, r, `
toggle = ["rightalt"]
[move]
left = ["left"]
[click]
left = ["space", "f"]
`)
	// CapsLock is an ordinary key again.
	kb, _, changed := r.route(in(evdev.KEY_CAPSLOCK, evPress))
	if changed || len(payload(kb)) != 1 {
		t.Error("capslock should type when it is not the toggle")
	}
	r.route(in(evdev.KEY_CAPSLOCK, evRelease))
	r.route(in(evdev.KEY_RIGHTALT, evPress))
	if _, _, changed := r.route(in(evdev.KEY_RIGHTALT, evRelease)); !changed {
		t.Fatal("rightalt did not toggle")
	}

	// A shared action presses once and releases once.
	click := func(v int32) *evdev.InputEvent {
		return &evdev.InputEvent{Type: evdev.EV_KEY, Code: evdev.BTN_LEFT, Value: v}
	}
	step := func(key evdev.EvCode, v int32, want ...*evdev.InputEvent) {
		t.Helper()
		kb, ptr, _ := r.route(in(key, v))
		if len(payload(kb)) != 0 {
			t.Errorf("%s typed: %v", keyName(key), describeAll(kb))
		}
		assertPayload(t, payload(ptr), want...)
	}
	step(evdev.KEY_SPACE, evPress, click(evPress))
	step(evdev.KEY_F, evPress)
	step(evdev.KEY_SPACE, evRelease)
	step(evdev.KEY_F, evRelease, click(evRelease))
	step(evdev.KEY_N, evPress) // no longer bound, and must not type either
	step(evdev.KEY_N, evRelease)

	r.route(in(evdev.KEY_LEFT, evPress))
	if r.pointerDevice.movement.activeX != evdev.KEY_H {
		t.Error("the left arrow did not move left")
	}
	r.route(in(evdev.KEY_LEFT, evRelease))
	if kb, _, _ := r.route(in(evdev.KEY_UP, evPress)); len(payload(kb)) != 1 {
		t.Error("an unbound arrow should still type")
	}
}

func TestRouter_ApplyingBindingsReleasesEverything(t *testing.T) {
	r := newTestRouter()
	r.route(in(evdev.KEY_CAPSLOCK, evRelease))
	r.route(in(evdev.KEY_N, evPress))
	useBindings(t, r, "[click]\nleft = [\"f\"]")
	kb, ptr, changed := r.route(in(evdev.KEY_1, evPress))
	if !changed || r.target != targetKeyboard {
		t.Error("new bindings should return to keyboard mode")
	}
	assertPayload(t, payload(ptr), &evdev.InputEvent{Type: evdev.EV_KEY, Code: evdev.BTN_LEFT, Value: evRelease})
	if len(payload(kb)) != 1 {
		t.Error("the key that triggered the change was lost")
	}
}

func TestBindingStore(t *testing.T) {
	file := filepath.Join(t.TempDir(), "state", "config.toml")
	s := newBindingStore(file)
	if s.config() != DefaultConfig {
		t.Error("a new store should use the defaults")
	}
	custom := "toggle = [\"f13\"]\n"
	if err := s.apply(custom); err != nil {
		t.Fatal(err)
	}
	if err := s.apply("toggle = []"); err == nil {
		t.Error("an invalid config was applied")
	}
	if again := newBindingStore(file); again.config() != custom || !again.current.Load().toggle[evdev.KEY_F13] {
		t.Error("the config did not survive a restart")
	}
	if err := os.WriteFile(file, []byte("garbage"), 0o644); err != nil {
		t.Fatal(err)
	}
	if newBindingStore(file).current.Load() != defaultBindings {
		t.Error("a damaged file should fall back to the defaults")
	}
}

func TestRouter_CustomTimeout(t *testing.T) {
	for _, tt := range []struct {
		config string
		wait   time.Duration
		want   routeTarget
	}{
		{"timeout = 3", 2 * time.Second, targetPointer},
		{"timeout = 3", 4 * time.Second, targetKeyboard},
		{"timeout = 60", 50 * time.Second, targetPointer},
		{"timeout = 0", 24 * time.Hour, targetPointer},
		{"", 11 * time.Second, targetKeyboard},
	} {
		synctest.Test(t, func(t *testing.T) {
			r := newTestRouter()
			defer r.stop()
			useBindings(t, r, tt.config)
			r.route(in(evdev.KEY_CAPSLOCK, evRelease))
			time.Sleep(tt.wait)
			synctest.Wait()
			if got := r.currentTarget(); got != tt.want {
				t.Errorf("%q after %v: %v, want %v", tt.config, tt.wait, got, tt.want)
			}
			// The next key must agree with the timer.
			r.route(in(evdev.KEY_1, evPress))
			if got := r.currentTarget(); got != tt.want {
				t.Errorf("%q after %v and a key: %v, want %v", tt.config, tt.wait, got, tt.want)
			}
		})
	}
}

// Turning the timeout off must also cancel a timer that is already running.
func TestRouter_TurningTimeoutOff(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newTestRouter()
		defer r.stop()
		r.route(in(evdev.KEY_CAPSLOCK, evRelease))
		time.Sleep(5 * time.Second)
		useBindings(t, r, "timeout = 0")
		r.route(in(evdev.KEY_CAPSLOCK, evPress)) // adopts the settings, back in keyboard mode
		r.route(in(evdev.KEY_CAPSLOCK, evRelease))
		time.Sleep(time.Hour)
		synctest.Wait()
		if r.currentTarget() != targetPointer {
			t.Error("left pointer mode although the timeout is off")
		}
	})
}
