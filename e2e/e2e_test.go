// Package e2e runs the real quill program with fake keyboards and checks what
// comes out of its virtual keyboard and pointer.
//
// Run it with `make e2e`. It needs root, for /dev/uinput. The quill it starts
// cannot see the real keyboards or the desktop session; see enterSandbox.
package e2e

import (
	"flag"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/holoplot/go-evdev"
)

var (
	enabled     = flag.Bool("e2e", false, "run the end-to-end test")
	quillBinary = flag.String("quill", "", "absolute path of the quill program to test")
)

func TestQuill(t *testing.T) {
	if !*enabled {
		t.Skip("run with: make e2e")
	}
	if os.Getenv(hostNamespace) == "" {
		if os.Geteuid() != 0 {
			t.Fatal("this needs root; run: make e2e")
		}
		if !filepath.IsAbs(*quillBinary) {
			t.Fatal("-quill must be an absolute path")
		}
		runInSandbox(t)
		return
	}
	enterSandbox(t)
	if err := os.Mkdir(outputNodes, 0o700); err != nil {
		t.Fatal(err)
	}

	first := &fakeKeyboard{name: "E2E First Keyboard", product: 1}
	second := &fakeKeyboard{name: "E2E Second Keyboard", product: 2}
	t.Cleanup(first.unplug)
	t.Cleanup(second.unplug)

	// Each step builds on the one before, so stop at the first failure. That
	// also keeps further keys away from the desktop if Quill has died.
	step := func(name string, f func(t *testing.T)) {
		if !t.Run(name, f) {
			t.FailNow()
		}
	}

	q := startQuill(t)
	step("waits for a keyboard", func(t *testing.T) {
		waitFor(t, "the log to say so", 5*time.Second, func() bool {
			return strings.Contains(q.log.String(), "waiting for a keyboard")
		})
		if m := mode(); m != "off" {
			t.Errorf("mode = %q, want off", m)
		}
		first.plugIn(t)
		q.attach(t, first)
	})
	step("only one copy runs", func(t *testing.T) {
		out, ok := quill("daemon")
		if ok || !strings.Contains(out, "already running") {
			t.Errorf("a second copy said: %s", out)
		}
	})
	step("typing", func(t *testing.T) { testTyping(t, q, first) })
	step("pointer mode", func(t *testing.T) { testPointer(t, q, first) })
	step("settings", func(t *testing.T) { testSettings(t, q, first) })
	step("several keyboards", func(t *testing.T) { testKeyboards(t, q, first, second) })
	step("stopping", func(t *testing.T) {
		first.send(t, evdev.KEY_F, press)
		q.expect(t, typed(evdev.KEY_F, press))
		if err := q.cmd.Process.Signal(syscall.SIGTERM); err != nil {
			t.Fatal(err)
		}
		select {
		case <-q.exited:
		case <-time.After(4 * time.Second):
			t.Fatal("Quill did not stop")
		}
		if q.err != nil {
			t.Errorf("exit: %v", q.err)
		}
		// The held key cannot stay stuck: Linux releases it when the virtual
		// keyboard goes away. That event is not checked, as it may be lost with
		// the device before the test can read it.
		q.collect()
		if m := mode(); m != "off" {
			t.Errorf("mode = %q, want off", m)
		}
		first.unplug() // the key is still held down on it
		first.plugIn(t)
	})

	q = startQuill(t)
	step("starting again after being killed", func(t *testing.T) {
		q.attach(t, first)
		_ = q.cmd.Process.Kill()
		<-q.exited
	})
	q = startQuill(t)
	step("typing after a restart", func(t *testing.T) {
		waitFor(t, "a new start", 5*time.Second, func() bool {
			return strings.Contains(q.log.String(), "using keyboard")
		})
		q.attach(t, first)
		if out, ok := quill("speed"); !ok || !strings.Contains(out, "120%") {
			t.Errorf("the speed was not remembered: %s", out)
		}
		first.tap(t, evdev.KEY_F)
		q.expect(t, typed(evdev.KEY_F, press), typed(evdev.KEY_F, release))
	})
}

func testTyping(t *testing.T, q *quillProcess, k *fakeKeyboard) {
	for _, code := range []evdev.EvCode{evdev.KEY_H, evdev.KEY_1, evdev.KEY_SPACE, evdev.KEY_ENTER} {
		k.tap(t, code)
		q.expect(t, typed(code, press), typed(code, release))
	}
	k.send(t, evdev.KEY_LEFTSHIFT, press)
	k.tap(t, evdev.KEY_A)
	k.send(t, evdev.KEY_LEFTSHIFT, release)
	q.expect(t, typed(evdev.KEY_LEFTSHIFT, press), typed(evdev.KEY_A, press), typed(evdev.KEY_A, release), typed(evdev.KEY_LEFTSHIFT, release))
}

func testPointer(t *testing.T, q *quillProcess, k *fakeKeyboard) {
	k.tap(t, evdev.KEY_CAPSLOCK)
	waitForMode(t, "pointer", time.Second)
	q.expect(t) // CapsLock itself must not get through

	for _, tt := range []struct {
		key  evdev.EvCode
		x, y int // direction
	}{{evdev.KEY_H, -1, 0}, {evdev.KEY_L, 1, 0}, {evdev.KEY_K, 0, -1}, {evdev.KEY_J, 0, 1}} {
		k.send(t, tt.key, press)
		time.Sleep(300 * time.Millisecond)
		k.send(t, tt.key, release)
		x, y := travel(t, q.collect())
		along, across := x*tt.x+y*tt.y, x*tt.y+y*tt.x
		if along < 10 || across != 0 {
			t.Errorf("%s moved by %d,%d", evdev.KEYToString[tt.key], x, y)
		}
		q.expect(t) // it stops on release
	}

	// A direction added later starts slowly, and does not slow the first.
	k.send(t, evdev.KEY_L, press)
	time.Sleep(time.Second)
	q.drain()
	k.send(t, evdev.KEY_K, press)
	time.Sleep(100 * time.Millisecond)
	x, y := travel(t, q.drain())
	k.send(t, evdev.KEY_K, release)
	k.send(t, evdev.KEY_L, release)
	q.collect()
	if x < 100 || y >= 0 || -y > x/4 {
		t.Errorf("adding up to a fast move right moved by %d,%d", x, y)
	}

	for key, btn := range map[evdev.EvCode]evdev.EvCode{
		evdev.KEY_N: evdev.BTN_LEFT, evdev.KEY_M: evdev.BTN_RIGHT, evdev.KEY_Q: evdev.BTN_SIDE, evdev.KEY_W: evdev.BTN_EXTRA,
	} {
		k.tap(t, key)
		q.expect(t, button(btn, press), button(btn, release))
	}

	k.send(t, evdev.KEY_S, press)
	for _, tt := range []struct {
		key  evdev.EvCode
		want output
	}{
		{evdev.KEY_J, moved(evdev.REL_WHEEL, -1)}, {evdev.KEY_K, moved(evdev.REL_WHEEL, 1)},
		{evdev.KEY_H, moved(evdev.REL_HWHEEL, -1)}, {evdev.KEY_L, moved(evdev.REL_HWHEEL, 1)}, // positive is right
	} {
		k.tap(t, tt.key)
		q.expect(t, tt.want)
	}
	k.send(t, evdev.KEY_S, release)
	q.expect(t)

	k.send(t, evdev.KEY_Z, press) // zooming is Ctrl on the keyboard and the wheel
	k.tap(t, evdev.KEY_J)
	k.send(t, evdev.KEY_Z, release)
	q.expect(t, typed(evdev.KEY_LEFTCTRL, press), moved(evdev.REL_WHEEL, 1), typed(evdev.KEY_LEFTCTRL, release))

	k.tap(t, evdev.KEY_T) // an unused letter types nothing
	q.expect(t)
	k.tap(t, evdev.KEY_1)
	q.expect(t, typed(evdev.KEY_1, press), typed(evdev.KEY_1, release))
	k.send(t, evdev.KEY_LEFTMETA, press) // shortcuts still work
	k.tap(t, evdev.KEY_L)
	k.send(t, evdev.KEY_LEFTMETA, release)
	q.expect(t, typed(evdev.KEY_LEFTMETA, press), typed(evdev.KEY_L, press), typed(evdev.KEY_L, release), typed(evdev.KEY_LEFTMETA, release))

	k.tap(t, evdev.KEY_CAPSLOCK)
	waitForMode(t, "keyboard", time.Second)
	k.tap(t, evdev.KEY_H)
	q.expect(t, typed(evdev.KEY_H, press), typed(evdev.KEY_H, release))
}

func testSettings(t *testing.T, q *quillProcess, k *fakeKeyboard) {
	file := filepath.Join(t.TempDir(), "config.toml")
	write := func(text string) {
		if err := os.WriteFile(file, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("[move]\nleft = [\"nonsense\"]\n")
	if out, ok := quill("config", "apply", file); ok || !strings.Contains(out, "nonsense") {
		t.Errorf("a broken config was not refused: %s", out)
	}

	write("toggle = [\"f13\"]\ntimeout = 1\n[click]\nleft = [\"f\"]\n")
	mustQuill(t, "config", "apply", file)
	k.tap(t, evdev.KEY_CAPSLOCK) // an ordinary key now
	q.expect(t, typed(evdev.KEY_CAPSLOCK, press), typed(evdev.KEY_CAPSLOCK, release))
	k.tap(t, evdev.KEY_F13)
	waitForMode(t, "pointer", time.Second)
	k.tap(t, evdev.KEY_F)
	q.expect(t, button(evdev.BTN_LEFT, press), button(evdev.BTN_LEFT, release))
	waitForMode(t, "keyboard", 2*time.Second) // the timeout, without another key

	if out, ok := quill("speed", "500"); ok || !strings.Contains(out, "160") {
		t.Errorf("a speed of 500 was not refused: %s", out)
	}
	mustQuill(t, "speed", "120") // checked again after the restart

	mustQuill(t, "config", "reset")
	k.tap(t, evdev.KEY_F)
	q.expect(t, typed(evdev.KEY_F, press), typed(evdev.KEY_F, release))
}

func testKeyboards(t *testing.T, q *quillProcess, first, second *fakeKeyboard) {
	types := func(k *fakeKeyboard) {
		t.Helper()
		k.tap(t, evdev.KEY_F)
		q.expect(t, typed(evdev.KEY_F, press), typed(evdev.KEY_F, release))
	}

	second.plugIn(t)
	var list map[string]listedKeyboard
	waitFor(t, "both keyboards to be listed", 3*time.Second, func() bool {
		list = listKeyboards(t)
		return len(list) == 2
	})
	if !list[first.name].Active || list[second.name].Active || list[second.name].Connection != "usb" {
		t.Fatalf("keyboards = %+v", list)
	}

	mustQuill(t, "keyboard", "select", list[second.name].ID)
	q.attach(t, second)
	types(second)

	second.unplug() // falls back, and returns when it is back
	q.attach(t, first)
	types(first)
	second.plugIn(t)
	q.attach(t, second)
	types(second)
	if list := listKeyboards(t); !list[second.name].Active || !list[second.name].Selected {
		t.Errorf("keyboards = %+v", list)
	}

	mustQuill(t, "keyboard", "select", list[first.name].ID)
	q.attach(t, first)
	types(first)
	second.unplug()

	first.unplug() // none left
	waitForMode(t, "off", 3*time.Second)
	first.plugIn(t)
	q.attach(t, first)
	types(first)
}
