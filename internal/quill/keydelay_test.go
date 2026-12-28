package quill

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"math/rand/v2"
	"os"
	"os/exec"
	"runtime"
	"slices"
	"testing"
	"time"

	"github.com/holoplot/go-evdev"
)

// The key delay test needs /dev/uinput, so it only runs through `make keydelay`.
var keyDelay = flag.Bool("keydelay", false, "measure the delay Quill adds to each key")

const (
	keyDelayEvents = 1200
	keyDelaySource = "Key Delay Test Source"
	keyDelayChild  = "QUILL_KEYDELAY_SOURCE" // tells the child process which device to use
)

// TestKeyDelay presses keys on a fake keyboard and times how long Quill, in
// keyboard mode, takes to pass them on. Quill runs in its own process, as it
// does in real use.
//
// The desktop never sees these keys: both devices are grabbed before the first
// press, and they only have F13 to F24.
func TestKeyDelay(t *testing.T) {
	if !*keyDelay {
		t.Skip("run with: make keydelay")
	}

	// The ID tells our devices from those of an installed Quill, which use the
	// same name. Grabbing the wrong one would block the real keyboard.
	id := evdev.InputID{BusType: evdev.BUS_VIRTUAL, Vendor: 0x5155, Product: uint16(rand.Uint32()), Version: 1}
	var keys []evdev.EvCode
	for code := evdev.EvCode(evdev.KEY_F13); code <= evdev.KEY_F24; code++ {
		keys = append(keys, code)
	}
	source, err := evdev.CreateDevice(keyDelaySource, id, map[evdev.EvType][]evdev.EvCode{evdev.EV_KEY: keys})
	if err != nil {
		t.Fatalf("cannot create the fake keyboard (this needs sudo): %v", err)
	}
	defer func() { _ = errors.Join(evdev.DestroyDevice(source), source.Close()) }()

	startKeyDelayChild(t, findTestDevice(t, keyDelaySource, id))

	output, err := evdev.Open(findTestDevice(t, "Quill Keyboard", id))
	if err != nil {
		t.Fatal(err)
	}
	defer output.Close()
	if err := output.Grab(); err != nil {
		t.Fatalf("cannot keep the test keys away from the desktop: %v", err)
	}

	type arrival struct {
		event *evdev.InputEvent
		at    time.Time
	}
	arrivals := make(chan arrival, 64)
	go func() {
		for {
			event, err := output.ReadOne()
			if err != nil {
				close(arrivals)
				return
			}
			if event.Type == evdev.EV_KEY {
				arrivals <- arrival{event, time.Now()}
			}
		}
	}()

	fmt.Printf("Sending %d key events through a test copy of Quill, about 30 seconds...\n", keyDelayEvents)
	var passedOn, received []time.Duration
	for i := range keyDelayEvents {
		code, value := keys[i/2%len(keys)], evPress
		if i%2 == 1 {
			value = evRelease
		}
		// Irregular gaps, so that presses do not line up with timers.
		time.Sleep(10*time.Millisecond + rand.N(30*time.Millisecond))

		if err := source.WriteOne(in(code, value)); err != nil {
			t.Fatal(err)
		}
		// The kernel delivers the key when the sync event arrives.
		sent := time.Now()
		if err := source.WriteOne(syncEvent); err != nil {
			t.Fatal(err)
		}

		select {
		case a, ok := <-arrivals:
			if !ok {
				t.Fatal("Quill's output device disappeared")
			}
			if a.event.Code != code || a.event.Value != value {
				t.Fatalf("event %d: sent %s %d, got %s %d", i, keyName(code), value, keyName(a.event.Code), a.event.Value)
			}
			// The kernel stamps the event when Quill sends it, in whole microseconds.
			stamped := time.Unix(a.event.Time.Unix())
			delay := stamped.Sub(sent.Truncate(time.Microsecond))
			if delay < 0 || stamped.After(a.at) {
				t.Fatalf("event %d: impossible timestamps; did the clock change? Please run it again", i)
			}
			passedOn = append(passedOn, delay)
			received = append(received, a.at.Sub(sent))
		case <-time.After(2 * time.Second):
			t.Fatalf("event %d (%s) was lost", i, keyName(code))
		}
	}

	fmt.Printf("\nAll %d events arrived, in order.\n\n", keyDelayEvents)
	fmt.Printf("%-34s %10s %10s %10s\n", "", "typical", "slowest 1%", "worst")
	printDelays("Quill passes the key on after", passedOn)
	printDelays("A program could read it after", received)
	fmt.Println()
}

func printDelays(label string, delays []time.Duration) {
	slices.Sort(delays)
	at := func(q float64) string {
		d := delays[int(q*float64(len(delays)-1))]
		return fmt.Sprintf("%.3f ms", float64(d)/float64(time.Millisecond))
	}
	fmt.Printf("%-34s %10s %10s %10s\n", label, at(0.5), at(0.99), at(1))
}

// findTestDevice returns the path of the one device with this name and ID.
func findTestDevice(t *testing.T, name string, id evdev.InputID) string {
	t.Helper()
	for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		paths, err := evdev.ListDevicePaths()
		if err != nil {
			t.Fatal(err)
		}
		for _, p := range paths {
			if p.Name != name {
				continue
			}
			dev, err := evdev.OpenWithFlags(p.Path, os.O_RDONLY)
			if err != nil {
				continue
			}
			got, err := dev.InputID()
			dev.Close()
			if err == nil && got == id {
				return p.Path
			}
		}
	}
	t.Fatalf("the test device %q did not appear", name)
	return ""
}

func startKeyDelayChild(t *testing.T, sourcePath string) {
	t.Helper()
	child := exec.Command(os.Args[0], "-test.run=^TestKeyDelayChild$")
	child.Env = append(os.Environ(), keyDelayChild+"="+sourcePath)
	child.Stderr = os.Stderr
	out, err := child.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = child.Process.Kill()
		_ = child.Wait()
	})
	if line, _ := bufio.NewReader(out).ReadString('\n'); line != "ready\n" {
		t.Fatalf("the test copy of Quill did not start: %s", line)
	}
}

// TestKeyDelayChild is the test copy of Quill. It follows runSession, without
// the pointer device, which typing does not use and which would talk to Hyprland.
// It ends when the fake keyboard disappears.
func TestKeyDelayChild(t *testing.T) {
	path := os.Getenv(keyDelayChild)
	if path == "" {
		t.Skip("only runs as part of TestKeyDelay")
	}
	runtime.GOMAXPROCS(MaxCores)
	source, err := evdev.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer source.Close()
	keyboard, err := createQuillKeyboard(source)
	if err != nil {
		t.Fatal(err)
	}
	defer keyboard.close()
	if err := source.Grab(); err != nil {
		t.Fatal(err)
	}
	if err := source.NonBlock(); err != nil {
		t.Fatal(err)
	}
	fmt.Println("ready")
	_ = pumpEvents(context.Background(), source, createRouter(newTestPointer(modeNormal), keyboard).route)
}
