package quill

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	"github.com/holoplot/go-evdev"
)

var (
	laptop = Keyboard{ID: "laptop", Name: "AT Translated Set 2 keyboard", Connection: "built-in"}
	usb    = Keyboard{ID: "usb", Name: "Keychron K2", Connection: "usb"}
	remap  = Keyboard{ID: "remap", Name: "Remapper virtual keyboard", Connection: "virtual"}
)

type fakeKeyboards struct {
	mu   sync.Mutex
	list []Keyboard
}

func (f *fakeKeyboards) set(list ...Keyboard) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.list = list
}

func (f *fakeKeyboards) scan() ([]Keyboard, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]Keyboard(nil), f.list...), nil
}

func (f *fakeKeyboards) fingerprint() string {
	list, _ := f.scan()
	ids := ""
	for _, kb := range list {
		ids += kb.ID + " "
	}
	return ids
}

func newTestSelector(t *testing.T, list ...Keyboard) (*keyboardSelector, *fakeKeyboards) {
	t.Helper()
	fake := &fakeKeyboards{list: list}
	s := newKeyboardSelector(filepath.Join(t.TempDir(), "state", "keyboard"))
	s.scan = fake.scan
	return s, fake
}

func expectPick(t *testing.T, s *keyboardSelector, want string) {
	t.Helper()
	kb, err := s.pick()
	if err != nil || kb.ID != want {
		t.Errorf("pick() = %q, %v; want %q", kb.ID, err, want)
	}
}

func TestSelector_PicksChosenThenFallsBack(t *testing.T) {
	s, fake := newTestSelector(t, remap, usb, laptop)
	expectPick(t, s, "laptop")

	if err := s.choose("usb"); err != nil {
		t.Fatal(err)
	}
	expectPick(t, s, "usb")
	fake.set(laptop)
	expectPick(t, s, "laptop")
	fake.set(laptop, usb)
	expectPick(t, s, "usb")

	// The choice survives a restart.
	restarted := newKeyboardSelector(s.file)
	restarted.scan = fake.scan
	expectPick(t, restarted, "usb")

	if err := s.choose("unplugged"); err == nil {
		t.Error("choosing a missing keyboard should fail")
	}
	expectPick(t, s, "usb")
	if err := s.choose(""); err != nil {
		t.Fatal(err)
	}
	expectPick(t, s, "laptop")

	fake.set()
	if _, err := s.pick(); !errors.Is(err, errNoKeyboard) {
		t.Errorf("err = %v, want errNoKeyboard", err)
	}
}

func TestSelector_UnusableChoiceFallsBackOnce(t *testing.T) {
	s, _ := newTestSelector(t, laptop, usb)
	if s.markBroken("laptop") {
		t.Error("an automatic pick has nothing to fall back from")
	}
	if err := s.choose("usb"); err != nil {
		t.Fatal(err)
	}
	if !s.markBroken("usb") {
		t.Error("the chosen keyboard should be skippable")
	}
	expectPick(t, s, "laptop")
	if err := s.choose("usb"); err != nil { // the user tries again
		t.Fatal(err)
	}
	expectPick(t, s, "usb")
}

func TestSelector_SwitchesOnlyWhenItShould(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, fake := newTestSelector(t, usb)
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		watch := func(current string) chan bool {
			done := make(chan bool, 1)
			go func() { done <- s.waitForSwitch(ctx, current, fake.fingerprint) }()
			synctest.Wait()
			return done
		}
		expect := func(when string, done chan bool, want bool) {
			t.Helper()
			time.Sleep(3 * deviceCheckInterval)
			synctest.Wait()
			select {
			case got := <-done:
				if !want || !got {
					t.Errorf("%s: switched = %v, want %v", when, got, want)
				}
			default:
				if want {
					t.Errorf("%s: did not switch", when)
				}
			}
		}

		done := watch("usb")
		fake.set(laptop, usb)
		expect("automatic, better keyboard appears", done, false)
		if err := s.choose("usb"); err != nil {
			t.Fatal(err)
		}
		expect("chose the one in use", done, false)
		if err := s.choose("laptop"); err != nil {
			t.Fatal(err)
		}
		expect("chose another", done, true)

		fake.set(usb)
		done = watch("usb") // fell back while the chosen one is away
		expect("chosen still away", done, false)
		fake.set(usb, laptop)
		expect("chosen came back", done, true)

		done = watch("laptop")
		cancel()
		synctest.Wait()
		if <-done {
			t.Error("cancelling must not count as a switch")
		}
	})
}

func TestIdenticalKeyboardsStayDistinct(t *testing.T) {
	twins := []Keyboard{{ID: "k", phys: "usb-1"}, {ID: "k", phys: "usb-2"}, {ID: "other"}}
	distinguishTwins(twins)
	if twins[0].ID == twins[1].ID || twins[2].ID != "other" {
		t.Fatalf("IDs = %q, %q, %q", twins[0].ID, twins[1].ID, twins[2].ID)
	}
	if kb, ok := matchKeyboard(twins, twins[1].ID); !ok || kb.phys != "usb-2" {
		t.Errorf("matched %+v", kb)
	}
	// With one twin unplugged, the other loses its suffix but still matches.
	if _, ok := matchKeyboard([]Keyboard{{ID: "k"}}, twins[1].ID); !ok {
		t.Error("remaining twin did not match")
	}
	if _, ok := matchKeyboard(twins, "missing"); ok {
		t.Error("matched a keyboard that is not there")
	}
}

func TestCanType(t *testing.T) {
	var full []evdev.EvCode
	for c := evdev.EvCode(evdev.KEY_ESC); c <= evdev.KEY_CAPSLOCK; c++ {
		full = append(full, c)
	}
	if !canType(full) {
		t.Error("a full keyboard was rejected")
	}
	if canType([]evdev.EvCode{evdev.KEY_POWER, evdev.KEY_VOLUMEUP, evdev.BTN_LEFT, evdev.KEY_ENTER}) {
		t.Error("a media remote was accepted")
	}
}

func TestPrintable(t *testing.T) {
	for in, want := range map[string]string{
		"Keychron K2":        "Keychron K2",
		"Evil\x1b[2J\nName":  "Evil[2JName",
		"\x00 ":              "Unnamed keyboard",
		"Clavier français é": "Clavier français é",
	} {
		if got := printable(in); got != want {
			t.Errorf("printable(%q) = %q, want %q", in, got, want)
		}
	}
	if got := printable(strings.Repeat("x", 500)); len(got) != 80 {
		t.Errorf("long name kept %d characters", len(got))
	}
}

func TestControl_ListAndSelect(t *testing.T) {
	s, _ := newTestSelector(t, laptop, usb)
	s.setActive("laptop")
	sock := filepath.Join(t.TempDir(), "control.sock")
	if err := os.WriteFile(sock, nil, 0o600); err != nil { // left by a crash
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := serveControl(ctx, sock, controller{keyboards: s, bindings: newBindingStore(filepath.Join(t.TempDir(), "config.toml")), speed: newPointerSpeed(filepath.Join(t.TempDir(), "speed"))}); err != nil {
		t.Fatal(err)
	}
	if err := serveControl(ctx, sock, controller{keyboards: s, bindings: newBindingStore(filepath.Join(t.TempDir(), "config.toml")), speed: newPointerSpeed(filepath.Join(t.TempDir(), "speed"))}); err == nil {
		t.Error("a second server took over a live socket")
	}

	list, err := control(sock, controlRequest{Command: "list"})
	if err != nil {
		t.Fatal(err)
	}
	if !list.Automatic || len(list.Keyboards) != 2 || !list.Keyboards[0].Active || list.Keyboards[0].Selected {
		t.Errorf("list = %+v", list)
	}
	list, err = control(sock, controlRequest{Command: "select", ID: "usb"})
	if err != nil {
		t.Fatal(err)
	}
	if list.Automatic || !list.Keyboards[1].Selected {
		t.Errorf("after select: %+v", list)
	}
	custom := "[move]\nleft = \"left\"\n"
	if _, err := control(sock, controlRequest{Command: "configure", Config: custom}); err != nil {
		t.Fatal(err)
	}
	if reply, err := control(sock, controlRequest{Command: "config"}); err != nil || reply.Config != custom {
		t.Errorf("config = %q, %v", reply.Config, err)
	}
	if _, err := control(sock, controlRequest{Command: "set-speed", Speed: 120}); err != nil {
		t.Fatal(err)
	}
	if reply, err := control(sock, controlRequest{Command: "speed"}); err != nil || reply.Speed != 120 {
		t.Errorf("speed = %d, %v", reply.Speed, err)
	}
	for _, req := range []controlRequest{{Command: "set-speed"}, {Command: "configure", Config: "nonsense = 1"}, {Command: "select", ID: "nope"}, {Command: "reboot"}} {
		if _, err := control(sock, req); err == nil {
			t.Errorf("%+v was accepted", req)
		}
	}
}

func TestUIDMayControl(t *testing.T) {
	for _, tt := range []struct {
		uid    uint32
		active string
		want   bool
	}{{0, "", true}, {958, "", true}, {1001, "1001", true}, {1000, "1001", false}, {1001, "", false}} {
		if got := uidMayControl(tt.uid, 958, tt.active); got != tt.want {
			t.Errorf("uid %d with %q active = %v, want %v", tt.uid, tt.active, got, tt.want)
		}
	}
}

// Switching relies on Close waking a read, on a file prepared the way evdev does it.
func TestCloseWakesPendingRead(t *testing.T) {
	path := filepath.Join(t.TempDir(), "fifo")
	if err := syscall.Mkfifo(path, 0o600); err != nil {
		t.Fatal(err)
	}
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := syscall.SetNonblock(int(f.Fd()), true); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		_, err := f.Read(make([]byte, 24))
		done <- err
	}()
	time.Sleep(50 * time.Millisecond)
	f.Close()
	select {
	case err := <-done:
		if err == nil {
			t.Error("read succeeded on a closed file")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("read is still blocked after Close")
	}
}
