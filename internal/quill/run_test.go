package quill

import (
	"context"
	"errors"
	"fmt"
	"os"
	"syscall"
	"testing"

	"github.com/holoplot/go-evdev"
)

type fakeReader struct {
	results []error // nil means "deliver an event"
	reads   int
}

func (f *fakeReader) ReadOne() (*evdev.InputEvent, error) {
	if f.reads >= len(f.results) {
		panic("read past the end: pumpEvents did not stop")
	}
	err := f.results[f.reads]
	f.reads++
	if err != nil {
		return nil, err
	}
	return &evdev.InputEvent{Type: evdev.EV_KEY, Code: evdev.KEY_A}, nil
}

func TestPumpEvents_StopsWhenKeyboardIsUnplugged(t *testing.T) {
	unplugged := &os.PathError{Op: "read", Path: "/dev/input/event3", Err: syscall.ENODEV}
	reader := &fakeReader{results: []error{nil, syscall.EINTR, nil, unplugged}}

	routed := 0
	err := pumpEvents(context.Background(), reader, func(*evdev.InputEvent) { routed++ })
	if !errors.Is(err, errKeyboardLost) || !errors.Is(err, syscall.ENODEV) {
		t.Errorf("err = %v, want errKeyboardLost wrapping ENODEV", err)
	}
	if routed != 2 {
		t.Errorf("routed %d events, want 2", routed)
	}
}

func TestPumpEvents_CancelIsNotAnError(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	reader := &fakeReader{results: []error{nil}}
	if err := pumpEvents(ctx, reader, func(*evdev.InputEvent) { cancel() }); err != nil {
		t.Errorf("err = %v, want nil", err)
	}
}

func TestIsErrno_WithTheEvdevLibrary(t *testing.T) {
	_, err := evdev.Open(os.DevNull) // not an input device
	if err == nil {
		t.Fatal("opened /dev/null as an input device")
	}
	if !isErrno(fmt.Errorf("failed to open: %w", err), syscall.ENOTTY) {
		t.Errorf("did not recognize %q", err)
	}
	if isErrno(err, syscall.EBUSY) || isErrno(nil, syscall.EBUSY) {
		t.Error("recognized the wrong error")
	}
	if !isErrno(&os.PathError{Op: "open", Path: "x", Err: syscall.ENODEV}, syscall.ENODEV) {
		t.Error("did not recognize an ordinary error")
	}
}
