package e2e

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/holoplot/go-evdev"
)

const (
	press   = 1
	release = 0

	// outputNodes holds device files for Quill's virtual devices. They are kept
	// out of /dev/input, as only keyboards belong there for Quill.
	outputNodes = "/run/quill-e2e"
)

// waitFor polls until ok returns true.
func waitFor(t *testing.T, what string, limit time.Duration, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(limit); !ok(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
	}
}

// fakeKeyboard is a keyboard that can be plugged in, typed on and unplugged.
type fakeKeyboard struct {
	name    string
	product uint16
	dev     *evdev.InputDevice
	node    string
}

func (k *fakeKeyboard) plugIn(t *testing.T) {
	t.Helper()
	var keys []evdev.EvCode
	for code := evdev.EvCode(evdev.KEY_ESC); code <= evdev.KEY_COMPOSE; code++ {
		keys = append(keys, code)
	}
	for code := evdev.EvCode(evdev.KEY_F13); code <= evdev.KEY_F24; code++ {
		keys = append(keys, code)
	}
	before, err := uinputDevices(os.Getpid())
	if err != nil {
		t.Fatal(err)
	}
	id := evdev.InputID{BusType: evdev.BUS_USB, Vendor: 0x5155, Product: k.product, Version: 1}
	if k.dev, err = evdev.CreateDevice(k.name, id, map[evdev.EvType][]evdev.EvCode{evdev.EV_KEY: keys}); err != nil {
		t.Fatalf("cannot create a fake keyboard: %v", err)
	}
	after, err := uinputDevices(os.Getpid())
	if err != nil {
		t.Fatal(err)
	}
	after = slices.DeleteFunc(after, func(n string) bool { return slices.Contains(before, n) })
	if len(after) != 1 {
		t.Fatalf("expected one new device, got %q", after)
	}
	if k.node, err = makeNode(after[0], "/dev/input"); err != nil {
		t.Fatal(err)
	}
}

func (k *fakeKeyboard) unplug() {
	if k.dev == nil {
		return
	}
	_ = errors.Join(evdev.DestroyDevice(k.dev), k.dev.Close(), os.Remove(k.node))
	k.dev = nil
}

// send presses or releases a key.
func (k *fakeKeyboard) send(t *testing.T, code evdev.EvCode, value int32) {
	t.Helper()
	for _, e := range []evdev.InputEvent{{Type: evdev.EV_KEY, Code: code, Value: value}, {Type: evdev.EV_SYN}} {
		if err := k.dev.WriteOne(&e); err != nil {
			t.Fatal(err)
		}
	}
}

func (k *fakeKeyboard) tap(t *testing.T, codes ...evdev.EvCode) {
	t.Helper()
	for _, code := range codes {
		k.send(t, code, press)
		k.send(t, code, release)
	}
}

// requireGrabbed makes sure that keys sent from here on reach only Quill. Call
// it only when Quill should have grabbed the keyboard, since it tries to itself.
func (k *fakeKeyboard) requireGrabbed(t *testing.T) {
	t.Helper()
	dev, err := evdev.Open(k.node)
	if err != nil {
		t.Fatal(err)
	}
	defer dev.Close()
	// The evdev library passes on only the text of the kernel's error.
	if err := dev.Grab(); err == nil || err.Error() != syscall.EBUSY.Error() {
		t.Fatalf("Quill has not taken over %q (%v); stopping before any key reaches the desktop", k.name, err)
	}
}

// output is an event from one of Quill's virtual devices.
type output struct {
	device string // "keyboard" or "pointer"
	typ    evdev.EvType
	code   evdev.EvCode
	value  int32
}

func (o output) String() string {
	return fmt.Sprintf("%s %s %d", o.device, evdev.CodeName(o.typ, o.code), o.value)
}

func typed(code evdev.EvCode, value int32) output {
	return output{"keyboard", evdev.EV_KEY, code, value}
}

func button(code evdev.EvCode, value int32) output {
	return output{"pointer", evdev.EV_KEY, code, value}
}

func moved(code evdev.EvCode, value int32) output {
	return output{"pointer", evdev.EV_REL, code, value}
}

type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// quillProcess is a running `quill daemon`.
type quillProcess struct {
	cmd    *exec.Cmd
	log    *lockedBuffer
	exited chan struct{}
	err    error // valid once exited is closed

	attached []string // devices being read
	outputs  chan output
}

func startQuill(t *testing.T) *quillProcess {
	t.Helper()
	q := &quillProcess{
		cmd:     exec.Command(*quillBinary, "daemon"),
		log:     &lockedBuffer{},
		exited:  make(chan struct{}),
		outputs: make(chan output, 4096),
	}
	q.cmd.Stdout, q.cmd.Stderr = q.log, q.log
	if err := q.cmd.Start(); err != nil {
		t.Fatal(err)
	}
	go func() {
		q.err = q.cmd.Wait()
		close(q.exited)
	}()
	t.Cleanup(func() {
		_ = q.cmd.Process.Kill()
		<-q.exited
		if t.Failed() {
			t.Logf("Quill's log:\n%s", q.log)
		}
	})
	return q
}

func mode() string {
	data, _ := os.ReadFile("/run/quill/mode")
	return strings.TrimSpace(string(data))
}

func waitForMode(t *testing.T, want string, limit time.Duration) {
	t.Helper()
	waitFor(t, "mode "+want, limit, func() bool { return mode() == want })
}

// attach waits until Quill uses k, then starts reading its new virtual devices.
// It grabs them first, so that the desktop never sees what the test does.
func (q *quillProcess) attach(t *testing.T, k *fakeKeyboard) {
	t.Helper()
	var fresh []string
	waitFor(t, "Quill to use "+k.name, 10*time.Second, func() bool {
		names, err := uinputDevices(q.cmd.Process.Pid)
		if err != nil {
			t.Fatal(err)
		}
		fresh = slices.DeleteFunc(names, func(n string) bool { return slices.Contains(q.attached, n) })
		return len(fresh) == 2 && len(names) == 2 && mode() == "keyboard"
	})
	time.Sleep(300 * time.Millisecond) // it grabs the keyboard right after creating its devices
	k.requireGrabbed(t)
	q.drain()

	q.attached = fresh
	seen := map[string]bool{}
	for _, sysname := range fresh {
		device, ok := map[string]string{"Quill Keyboard": "keyboard", "Quill Pointer": "pointer"}[deviceName(sysname)]
		if !ok || seen[device] {
			t.Fatalf("unexpected device %q", deviceName(sysname))
		}
		seen[device] = true
		node, err := makeNode(sysname, outputNodes)
		if err != nil {
			t.Fatal(err)
		}
		dev, err := evdev.Open(node)
		if err != nil {
			t.Fatal(err)
		}
		if err := dev.Grab(); err != nil {
			t.Fatalf("cannot keep Quill's output from the desktop: %v", err)
		}
		_ = os.Remove(node) // numbers get reused; the open file stays valid
		go func() {
			defer dev.Close()
			for {
				e, err := dev.ReadOne()
				if err != nil {
					return // the device is gone
				}
				if e.Type != evdev.EV_SYN {
					q.outputs <- output{device, e.Type, e.Code, e.Value}
				}
			}
		}()
	}
}

// drain returns the output so far without waiting.
func (q *quillProcess) drain() []output {
	var got []output
	for {
		select {
		case o := <-q.outputs:
			got = append(got, o)
		default:
			return got
		}
	}
}

// collect returns the output until none has come for a while.
func (q *quillProcess) collect() []output {
	var got []output
	for {
		select {
		case o := <-q.outputs:
			got = append(got, o)
		case <-time.After(100 * time.Millisecond):
			return got
		}
	}
}

// expect checks for exactly these events, in this order for each device.
func (q *quillProcess) expect(t *testing.T, want ...output) {
	t.Helper()
	got := q.collect()
	byDevice := func(a, b output) int { return strings.Compare(a.device, b.device) }
	slices.SortStableFunc(got, byDevice)
	slices.SortStableFunc(want, byDevice)
	if !slices.Equal(got, want) {
		t.Fatalf("Quill sent %v, want %v", got, want)
	}
}

// travel adds up pointer movement, and fails on any other output.
func travel(t *testing.T, events []output) (x, y int) {
	t.Helper()
	for _, o := range events {
		switch {
		case o.device == "pointer" && o.typ == evdev.EV_REL && o.code == evdev.REL_X:
			x += int(o.value)
		case o.device == "pointer" && o.typ == evdev.EV_REL && o.code == evdev.REL_Y:
			y += int(o.value)
		default:
			t.Fatalf("unexpected %v while moving", o)
		}
	}
	return x, y
}

// quill runs a command and returns its output and whether it succeeded.
func quill(args ...string) (string, bool) {
	out, err := exec.Command(*quillBinary, args...).CombinedOutput()
	return string(out), err == nil
}

func mustQuill(t *testing.T, args ...string) string {
	t.Helper()
	out, ok := quill(args...)
	if !ok {
		t.Fatalf("quill %s failed: %s", strings.Join(args, " "), out)
	}
	return out
}

type listedKeyboard struct {
	ID, Name, Connection string
	Active, Selected     bool
}

func listKeyboards(t *testing.T) map[string]listedKeyboard {
	t.Helper()
	var list struct{ Keyboards []listedKeyboard }
	if err := json.Unmarshal([]byte(mustQuill(t, "keyboard", "list", "--json")), &list); err != nil {
		t.Fatal(err)
	}
	byName := map[string]listedKeyboard{}
	for _, k := range list.Keyboards {
		byName[k.Name] = k
	}
	return byName
}
