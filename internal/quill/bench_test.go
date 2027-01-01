package quill

import (
	"encoding/binary"
	"os"
	"testing"
	"time"

	"github.com/holoplot/go-evdev"
)

// nullDevice encodes and writes events as a real device does, but nothing receives them.
type nullDevice struct{ file *os.File }

func (d nullDevice) WriteOne(event *evdev.InputEvent) error {
	return binary.Write(d.file, binary.LittleEndian, event)
}

func newBenchRouter(b *testing.B) *router {
	b.Helper()
	file, err := os.OpenFile(os.DevNull, os.O_WRONLY, 0)
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { file.Close() })
	dev := nullDevice{file}
	return createRouter(
		&quillPointer{virtualDevice: virtualDevice{eventWriter: dev}, pointerMode: modeNormal},
		&quillKeyboard{virtualDevice: virtualDevice{eventWriter: dev}},
	)
}

// benchmarkKey measures a full key stroke: press and release, each with its sync event.
func benchmarkKey(b *testing.B, r *router, code evdev.EvCode) {
	press, release := in(code, evPress), in(code, evRelease)
	b.ReportAllocs()
	for b.Loop() {
		r.route(press)
		r.route(syncEvent)
		r.route(release)
		r.route(syncEvent)
	}
}

func BenchmarkTyping(b *testing.B) {
	benchmarkKey(b, newBenchRouter(b), evdev.KEY_F)
}

func BenchmarkClick(b *testing.B) {
	r := newBenchRouter(b)
	r.route(in(evdev.KEY_CAPSLOCK, evRelease))
	benchmarkKey(b, r, evdev.KEY_N)
	r.stop()
}

// BenchmarkPointerStep is the calculation done every 10ms while the pointer moves.
func BenchmarkPointerStep(b *testing.B) {
	m := movementState{
		activeX:      evdev.KEY_H,
		activeY:      evdev.KEY_J,
		edgeProvider: &mockEdgeProvider{distance: 200, totalDim: 1080, ok: true},
	}
	now := time.Duration(0)
	b.ReportAllocs()
	for b.Loop() {
		now += tickerInterval
		m.step(modeNormal, now)
	}
}

// BenchmarkHyprlandEdge asks the running Hyprland for the distance to the
// screen edge, which every pointer step also does.
func BenchmarkHyprlandEdge(b *testing.B) {
	h := NewHyprlandClient(newPointerSpeed(""))
	if !h.refresh(hyprlandSocketCandidates()) {
		b.Skip("Hyprland is not running")
	}
	for b.Loop() {
		if _, _, ok := h.DistanceToEdge(evdev.KEY_H); !ok {
			b.Fatal("Hyprland did not answer")
		}
	}
}
