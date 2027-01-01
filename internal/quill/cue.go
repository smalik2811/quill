package quill

import (
	"fmt"
	"log"
	"strings"
	"sync"

	"github.com/holoplot/go-evdev"
)

// The mouse pointer itself shows the mode: visible in pointer mode, hidden in
// keyboard mode until a touchpad or mouse moves it. Hyprland does the hiding,
// with cursor:hide_on_key_press. Quill turns that option on and off as the mode
// changes. It never moves the pointer to make it appear, because that would
// focus the window below it.

type cueState int

const (
	cueOff     cueState = iota // the user's own Hyprland setting applies
	cueVisible                 // key presses do not hide the pointer
	cueHidden                  // key presses hide the pointer
)

// cueKey means nothing in keyboard layouts, so programs ignore it.
const cueKey = evdev.KEY_UNKNOWN

// modeCue passes the wanted state to the goroutine that talks to Hyprland, so
// that a slow reply never delays a key.
type modeCue struct {
	wake chan struct{}
	hide func() // hides the pointer now, by pressing cueKey; set before the first hideNow

	mu      sync.Mutex
	state   cueState
	hideNow bool

	warnOnce sync.Once
}

func newModeCue() *modeCue {
	return &modeCue{wake: make(chan struct{}, 1)}
}

// set never blocks. With hideNow, the pointer is hidden without waiting for
// the next key press.
func (c *modeCue) set(state cueState, hideNow bool) {
	if c == nil {
		return
	}
	c.mu.Lock()
	c.hideNow = state == cueHidden && (hideNow || c.hideNow)
	c.state = state
	c.mu.Unlock()
	select {
	case c.wake <- struct{}{}:
	default:
	}
}

func (c *modeCue) take() (state cueState, hideNow bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	hideNow, c.hideNow = c.hideNow, false
	return c.state, hideNow
}

// applyCue brings Hyprland in line with the wanted state.
func (h *HyprlandClient) applyCue() {
	if h.cue == nil || h.linkState() != HyprlandConnected {
		return // done on connecting
	}
	state, hideNow := h.cue.take()
	if err := h.setHideOnKeyPress(state); err != nil {
		h.cue.warnOnce.Do(func() { log.Printf("the mouse pointer cannot show the mode: %v", err) })
		return
	}
	if hideNow && h.cue.hide != nil {
		h.cue.hide()
	}
}

// setHideOnKeyPress keeps the user's own value in a Lua variable. Reloading
// Hyprland's config resets both, and the variable outlives a crash of Quill.
func (h *HyprlandClient) setHideOnKeyPress(state cueState) error {
	command := `eval if quill_user_hide_on_key_press ~= nil then ` +
		`hl.config({ cursor = { hide_on_key_press = quill_user_hide_on_key_press } }) ` +
		`quill_user_hide_on_key_press = nil end`
	if state != cueOff {
		command = fmt.Sprintf(`eval if quill_user_hide_on_key_press == nil then `+
			`quill_user_hide_on_key_press = hl.get_config("cursor.hide_on_key_press") end `+
			`hl.config({ cursor = { hide_on_key_press = %t } })`, state == cueHidden)
	}
	reply, err := h.sendCommand(command)
	if err != nil {
		return err
	}
	if answer := strings.TrimSpace(string(reply)); answer != "ok" {
		return fmt.Errorf("Hyprland refused the setting: %s", answer)
	}
	return nil
}

// updateCue must be called with mu held.
func (r *router) updateCue(hideNow bool) {
	switch {
	case !r.bindings.hidePointer:
		r.modeCue.set(cueOff, false)
	case r.target == targetPointer:
		r.modeCue.set(cueVisible, false)
	default:
		r.modeCue.set(cueHidden, hideNow)
	}
}

// hidePointerNow runs a moment after the switch to keyboard mode.
func (r *router) hidePointerNow() {
	r.mu.Lock()
	defer r.mu.Unlock()
	// With a key held, another one could end its repeating or disturb a
	// shortcut. The next key press hides the pointer anyway.
	if r.stopped || r.target != targetKeyboard || len(r.keyboardDevice.heldKeys) > 0 {
		return
	}
	for _, value := range []inputVal{evPress, evRelease} {
		r.keyboardDevice.WriteOne(&evdev.InputEvent{Type: evdev.EV_KEY, Code: cueKey, Value: value})
		r.keyboardDevice.WriteOne(syncEvent)
	}
}
