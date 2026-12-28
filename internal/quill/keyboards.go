package quill

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode"

	"github.com/holoplot/go-evdev"
)

// keyboardChoicePath remembers the chosen keyboard across restarts.
const keyboardChoicePath = "/var/lib/quill/keyboard"

// Keyboard describes a connected keyboard.
type Keyboard struct {
	// ID survives reconnecting and rebooting, unlike the /dev/input path.
	ID         string `json:"id"`
	Name       string `json:"name"`
	Connection string `json:"connection"` // built-in, usb, bluetooth, virtual or other
	Active     bool   `json:"active"`     // Quill is using it now
	Selected   bool   `json:"selected"`   // the user chose it

	path string
	phys string
}

// scanKeyboards lists every connected keyboard except Quill's own.
func scanKeyboards() ([]Keyboard, error) {
	paths, err := evdev.ListDevicePaths()
	if err != nil {
		return nil, fmt.Errorf("failed to list input devices, got: %w", err)
	}
	if len(paths) == 0 && os.Geteuid() != 0 {
		return nil, fmt.Errorf("%w: no input devices accessible; install the service with 'sudo quill install', or run with sudo", errNoKeyboard)
	}

	var keyboards []Keyboard
	for _, p := range paths {
		if isQuillDevice(p.Name) {
			continue
		}
		if kb, ok := inspectKeyboard(p); ok {
			keyboards = append(keyboards, kb)
		}
	}
	distinguishTwins(keyboards)
	return keyboards, nil
}

func isQuillDevice(name string) bool {
	return strings.HasPrefix(strings.ToLower(name), "quill ")
}

func inspectKeyboard(p evdev.InputPath) (Keyboard, bool) {
	dev, err := evdev.OpenWithFlags(p.Path, os.O_RDONLY)
	if err != nil {
		return Keyboard{}, false
	}
	defer dev.Close()

	id, err := dev.InputID()
	if err != nil || !canType(dev.CapableEvents(evdev.EV_KEY)) {
		return Keyboard{}, false
	}
	serial, _ := dev.UniqueID()
	phys, _ := dev.PhysicalLocation()
	return Keyboard{
		ID:         keyboardID(id, p.Name, serial),
		Name:       printable(p.Name),
		Connection: connectionName(id.BusType),
		path:       p.Path,
		phys:       phys,
	}, true
}

// canType tells keyboards from power buttons, media keys and mice, which also
// send key events. The keys are the ones Quill needs.
func canType(codes []evdev.EvCode) bool {
	has := make(map[evdev.EvCode]bool, len(codes))
	for _, c := range codes {
		has[c] = true
	}
	for _, need := range []evdev.EvCode{
		evdev.KEY_CAPSLOCK, evdev.KEY_H, evdev.KEY_J, evdev.KEY_K, evdev.KEY_L,
		evdev.KEY_A, evdev.KEY_Z, evdev.KEY_ENTER,
	} {
		if !has[need] {
			return false
		}
	}
	return true
}

func keyboardID(id evdev.InputID, name, serial string) string {
	return fmt.Sprintf("%04x-%04x-%04x-%s", id.BusType, id.Vendor, id.Product, shortHash(name+"\x00"+serial))
}

func shortHash(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:4])
}

const twinSeparator = "@"

// distinguishTwins adds the port to the IDs of otherwise identical keyboards.
func distinguishTwins(keyboards []Keyboard) {
	count := map[string]int{}
	for _, kb := range keyboards {
		count[kb.ID]++
	}
	for i := range keyboards {
		if count[keyboards[i].ID] > 1 {
			keyboards[i].ID += twinSeparator + shortHash(keyboards[i].phys)
		}
	}
}

// printable drops control characters: names come from the device, and end up in terminals.
func printable(name string) string {
	name = strings.Map(func(r rune) rune {
		if unicode.IsPrint(r) {
			return r
		}
		return -1
	}, name)
	if r := []rune(name); len(r) > 80 {
		name = string(r[:80])
	}
	if name = strings.TrimSpace(name); name == "" {
		return "Unnamed keyboard"
	}
	return name
}

func connectionName(bus uint16) string {
	switch bus {
	case evdev.BUS_USB:
		return "usb"
	case evdev.BUS_BLUETOOTH:
		return "bluetooth"
	case evdev.BUS_I8042, evdev.BUS_I2C, evdev.BUS_HOST, evdev.BUS_SPI:
		return "built-in"
	case evdev.BUS_VIRTUAL:
		return "virtual"
	default:
		return "other"
	}
}

// matchKeyboard finds the keyboard with this ID. An ID also matches when its
// identical twin has since been connected or removed.
func matchKeyboard(keyboards []Keyboard, id string) (Keyboard, bool) {
	for _, kb := range keyboards {
		if kb.ID == id {
			return kb, true
		}
	}
	base, _, _ := strings.Cut(id, twinSeparator)
	for _, kb := range keyboards {
		if kbBase, _, _ := strings.Cut(kb.ID, twinSeparator); kbBase == base {
			return kb, true
		}
	}
	return Keyboard{}, false
}

// automaticKeyboard prefers real keyboards, then ones that call themselves a keyboard.
func automaticKeyboard(keyboards []Keyboard) (Keyboard, bool) {
	best, bestScore := Keyboard{}, -1
	for _, kb := range keyboards {
		score := 0
		if kb.Connection != "virtual" {
			score += 2
		}
		if strings.Contains(strings.ToLower(kb.Name), "keyboard") {
			score++
		}
		if score > bestScore {
			best, bestScore = kb, score
		}
	}
	return best, bestScore >= 0
}

// keyboardSelector decides which keyboard to use.
type keyboardSelector struct {
	file    string
	scan    func() ([]Keyboard, error)
	changed chan struct{} // signalled when the user makes a choice

	mu     sync.Mutex
	choice string // ID, or empty for automatic
	active string // ID in use, or empty
	broken string // ID of a chosen keyboard that could not be used
}

func newKeyboardSelector(file string) *keyboardSelector {
	s := &keyboardSelector{file: file, scan: scanKeyboards, changed: make(chan struct{}, 1)}
	if data, err := os.ReadFile(file); err == nil {
		s.choice = strings.TrimSpace(string(data))
	} else if !errors.Is(err, os.ErrNotExist) {
		log.Printf("cannot read the chosen keyboard: %v", err)
	}
	return s
}

// pick returns the keyboard to use now: the chosen one if connected, else automatic.
func (s *keyboardSelector) pick() (Keyboard, error) {
	keyboards, err := s.scan()
	if err != nil {
		return Keyboard{}, err
	}
	s.mu.Lock()
	choice, broken := s.choice, s.broken
	s.mu.Unlock()

	if choice != "" {
		if kb, ok := matchKeyboard(keyboards, choice); ok && kb.ID != broken {
			return kb, nil
		}
	}
	var usable []Keyboard
	for _, kb := range keyboards {
		if kb.ID != broken {
			usable = append(usable, kb)
		}
	}
	if kb, ok := automaticKeyboard(usable); ok {
		return kb, nil
	}
	return Keyboard{}, fmt.Errorf("%w: none is connected", errNoKeyboard)
}

func (s *keyboardSelector) setActive(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.active = id
}

// markBroken makes pick avoid a chosen keyboard until the next choice. It
// reports false if id was not the user's choice, so there is nothing to fall back from.
func (s *keyboardSelector) markBroken(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.choice == "" || s.broken == id {
		return false
	}
	s.broken = id
	return true
}

// list returns the connected keyboards and whether the choice is automatic.
func (s *keyboardSelector) list() ([]Keyboard, bool, error) {
	keyboards, err := s.scan()
	if err != nil && !errors.Is(err, errNoKeyboard) {
		return nil, false, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	chosen, found := matchKeyboard(keyboards, s.choice)
	for i := range keyboards {
		keyboards[i].Active = keyboards[i].ID == s.active
		keyboards[i].Selected = found && s.choice != "" && keyboards[i].ID == chosen.ID
	}
	return keyboards, s.choice == "", nil
}

// choose saves the user's choice and applies it. An empty id means automatic.
func (s *keyboardSelector) choose(id string) error {
	if id != "" {
		keyboards, err := s.scan()
		if err != nil {
			return err
		}
		kb, ok := matchKeyboard(keyboards, id)
		if !ok {
			return errors.New("that keyboard is not connected")
		}
		id = kb.ID
	}
	if err := saveFile(s.file, id+"\n"); err != nil {
		return fmt.Errorf("cannot save the choice: %w", err)
	}

	s.mu.Lock()
	s.choice, s.broken = id, ""
	s.mu.Unlock()
	select {
	case s.changed <- struct{}{}:
	default: // a change is already pending
	}
	return nil
}

func saveFile(path, content string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, []byte(content), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

const deviceCheckInterval = 2 * time.Second

// waitForSwitch returns true when Quill should move from current to another
// keyboard: the user chose one, or the chosen one was connected. It returns
// false when ctx ends.
func (s *keyboardSelector) waitForSwitch(ctx context.Context, current string, devices func() string) bool {
	ticker := time.NewTicker(deviceCheckInterval)
	defer ticker.Stop()
	seen := devices()
	for {
		userChose := false
		select {
		case <-ctx.Done():
			return false
		case <-s.changed:
			userChose = true
		case <-ticker.C:
			now := devices()
			if now == seen {
				continue
			}
			seen = now
		}

		s.mu.Lock()
		automatic := s.choice == ""
		s.mu.Unlock()
		if automatic && !userChose {
			continue // do not jump around as keyboards come and go
		}
		if kb, err := s.pick(); err == nil && kb.ID != current {
			return true
		}
	}
}

// inputDevicesFingerprint changes when devices come or go, or when udev grants
// access to one. It opens nothing, so it is cheap to poll.
func inputDevicesFingerprint() string {
	entries, _ := os.ReadDir("/dev/input")
	var b strings.Builder
	for _, e := range entries {
		info, err := e.Info()
		if err != nil {
			continue
		}
		gid := uint32(0)
		if st, ok := info.Sys().(*syscall.Stat_t); ok {
			gid = st.Gid
		}
		fmt.Fprintf(&b, "%s %v %d %d\n", e.Name(), info.Mode(), gid, info.ModTime().UnixNano())
	}
	return b.String()
}

// waitForKeyRelease delays taking a keyboard over until no key is held. The
// desktop would otherwise never see the release, and repeat the key forever.
func waitForKeyRelease(ctx context.Context, dev *evdev.InputDevice) {
	deadline := time.Now().Add(3 * time.Second)
	for ctx.Err() == nil && time.Now().Before(deadline) {
		state, err := dev.State(evdev.EV_KEY)
		if err != nil {
			return
		}
		held := false
		for _, down := range state {
			held = held || down
		}
		if !held {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
}
