package quill

import (
	"context"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/holoplot/go-evdev"
)

// cueTest connects a router to a fake Hyprland. Nothing runs by itself: apply
// does what the watcher would do.
type cueTest struct {
	*testRouter
	server *mockHyprlandServer
	client *HyprlandClient
}

func newCueTest(t *testing.T, config string) *cueTest {
	t.Helper()
	server, sock := startMockHyprlandServer(t)
	c := &cueTest{testRouter: newTestRouter(), server: server, client: NewHyprlandClient(newPointerSpeed(filepath.Join(t.TempDir(), "speed")))}
	c.client.socketPath = sock
	c.client.cue = newModeCue()
	c.client.cue.hide = c.hidePointerNow
	c.modeCue = c.client.cue
	useBindings(t, c.testRouter, config)
	c.start()
	return c
}

// apply returns what Hyprland was told and the keys sent for the cue.
func (c *cueTest) apply() (told string, keys []*evdev.InputEvent) {
	select {
	case <-c.client.cue.wake:
		c.client.applyCue()
	default:
	}
	c.server.mu.Lock()
	defer c.server.mu.Unlock()
	for _, cmd := range c.server.lastCmds {
		switch {
		case strings.Contains(cmd, "hide_on_key_press = true"):
			told += "hide "
		case strings.Contains(cmd, "hide_on_key_press = false"):
			told += "show "
		case strings.Contains(cmd, "hide_on_key_press = quill_user_hide_on_key_press"):
			told += "restore "
		default:
			told += cmd
		}
	}
	c.server.lastCmds = nil
	return strings.TrimSpace(told), payload(readDeviceEvents(c.kbReader))
}

func (c *cueTest) expect(t *testing.T, when, told string, cueKeyTapped bool) {
	t.Helper()
	gotTold, keys := c.apply()
	if gotTold != told {
		t.Errorf("%s: told Hyprland %q, want %q", when, gotTold, told)
	}
	var want []string
	if cueKeyTapped {
		want = []string{ev(evdev.EV_KEY, cueKey, 1).String(), ev(evdev.EV_KEY, cueKey, 0).String()}
	}
	var got []string
	for _, k := range keys {
		got = append(got, k.String())
	}
	if !slices.Equal(got, want) {
		t.Errorf("%s: pressed %v, want %v", when, got, want)
	}
}

func (c *cueTest) tap(code evdev.EvCode) {
	c.route(in(code, evPress))
	c.route(in(code, evRelease))
}

func TestCue_FollowsTheMode(t *testing.T) {
	c := newCueTest(t, "")
	c.expect(t, "at the start", "hide", false)
	c.tap(evdev.KEY_CAPSLOCK)
	c.expect(t, "in pointer mode", "show", false)

	// Hyprland no longer hides the pointer on key presses, so these need nothing.
	c.route(in(evdev.KEY_LEFTMETA, evPress))
	c.tap(evdev.KEY_2)
	c.route(in(evdev.KEY_LEFTMETA, evRelease))
	c.route(in(evdev.KEY_Z, evPress))
	c.tap(evdev.KEY_J)
	c.route(in(evdev.KEY_Z, evRelease))
	c.expect(t, "after a shortcut and zooming", "", false)

	c.tap(evdev.KEY_CAPSLOCK)
	c.expect(t, "back in keyboard mode", "hide", true)
	c.tap(evdev.KEY_H)
	c.expect(t, "while typing", "", false)
}

func TestCue_HidesOnTimeout(t *testing.T) {
	c := newCueTest(t, "timeout = 1")
	c.tap(evdev.KEY_CAPSLOCK)
	c.expect(t, "in pointer mode", "show", false)
	c.mu.Lock()
	c.expireIfIdle(c.currentTime().Add(time.Second))
	c.mu.Unlock()
	c.expect(t, "after the timeout", "hide", true)
}

func TestCue_KeyIsNotPressedAtABadMoment(t *testing.T) {
	c := newCueTest(t, "")
	c.tap(evdev.KEY_CAPSLOCK)
	c.expect(t, "in pointer mode", "show", false)
	c.tap(evdev.KEY_CAPSLOCK)
	c.route(in(evdev.KEY_LEFTSHIFT, evPress))
	c.expect(t, "with a key held", "hide", false)
	c.route(in(evdev.KEY_LEFTSHIFT, evRelease))

	c.tap(evdev.KEY_CAPSLOCK)
	c.tap(evdev.KEY_CAPSLOCK)
	c.tap(evdev.KEY_CAPSLOCK)
	c.expect(t, "switched faster than Hyprland answers", "show", false)

	// The mode changes again between Hyprland's answer and the key.
	c.hidePointerNow()
	c.expect(t, "already in pointer mode again", "", false)

	c.tap(evdev.KEY_CAPSLOCK)
	c.stop()
	c.expect(t, "stopping", "hide", false)
}

func TestCue_HidingSurvivesALaterUpdate(t *testing.T) {
	cue := newModeCue()
	cue.set(cueHidden, true)
	cue.set(cueHidden, false) // for example, newly applied settings
	if state, hideNow := cue.take(); state != cueHidden || !hideNow {
		t.Errorf("take() = %v, %v", state, hideNow)
	}
	if _, hideNow := cue.take(); hideNow {
		t.Error("hides twice")
	}
}

func TestCue_CanBeTurnedOff(t *testing.T) {
	c := newCueTest(t, "hide_pointer = false")
	c.expect(t, "at the start", "restore", false)
	c.tap(evdev.KEY_CAPSLOCK)
	c.expect(t, "in pointer mode", "restore", false)
	c.tap(evdev.KEY_CAPSLOCK)
	c.expect(t, "in keyboard mode", "restore", false)

	useBindings(t, c.testRouter, "")
	c.route(in(evdev.KEY_H, evPress))
	if told, _ := c.apply(); told != "hide" {
		t.Errorf("turned on: told Hyprland %q", told)
	}
}

func TestCue_NoKeyIfHyprlandRefuses(t *testing.T) {
	c := newCueTest(t, "")
	c.server.mu.Lock()
	c.server.reply = "error: no such option"
	c.server.mu.Unlock()
	c.tap(evdev.KEY_CAPSLOCK)
	c.tap(evdev.KEY_CAPSLOCK)
	c.expect(t, "refused", "hide", false)

	c.client.socketPath = ""
	c.tap(evdev.KEY_CAPSLOCK)
	c.tap(evdev.KEY_CAPSLOCK)
	c.expect(t, "not connected", "", false)
}

// Applies changes as the watcher does, while keys come in; run with -race.
func TestCue_ApplyingWhileKeysComeIn(t *testing.T) {
	c := newCueTest(t, "")
	ctx, stop := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			select {
			case <-ctx.Done():
				c.client.cue.set(cueOff, false)
				c.client.applyCue()
				return
			case <-c.client.cue.wake:
				c.client.applyCue()
			}
		}
	}()
	for range 20 {
		c.tap(evdev.KEY_CAPSLOCK)
	}
	c.stop()
	stop()
	<-done
	c.server.mu.Lock()
	last := c.server.lastCmds[len(c.server.lastCmds)-1]
	c.server.mu.Unlock()
	if !strings.Contains(last, "= nil end") || strings.Contains(last, "get_config") {
		t.Errorf("the user's setting was not put back: %q", last)
	}
}

func TestParseBindings_HidePointer(t *testing.T) {
	for text, want := range map[string]bool{"": true, "hide_pointer = true": true, "hide_pointer = false": false} {
		if b, err := parseBindings(text); err != nil || b.hidePointer != want {
			t.Errorf("%q: hidePointer = %v, %v", text, b, err)
		}
	}
	for text, want := range map[string]string{
		`hide_pointer = "no"`:           "must be true or false",
		"[click]\nhide_pointer = false": "above the first [section]",
	} {
		if _, err := parseBindings(text); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: error %v, want %q", text, err, want)
		}
	}
}
