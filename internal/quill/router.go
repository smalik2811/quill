package quill

import (
	"slices"
	"sync"
	"time"

	"github.com/holoplot/go-evdev"
)

//go:generate stringer -type=routeTarget
type routeTarget int

const (
	targetKeyboard routeTarget = iota
	targetPointer
)

type router struct {
	mu              sync.Mutex // guards everything below; the idle timer runs concurrently with route
	pointerDevice   *quillPointer
	keyboardDevice  *quillKeyboard
	target          routeTarget
	lastEventTime   time.Time
	now             func() time.Time
	activeKeyTarget map[evdev.EvCode]routeTarget
	idleTimer       *time.Timer

	bindings *bindings
	// currentBindings, if set, is asked before each event for newly applied bindings.
	currentBindings func() *bindings
	// pressed tracks the physical keys held for each pointer action, because
	// several keys may share one.
	pressed map[evdev.EvCode]map[evdev.EvCode]bool

	modeCue *modeCue // may be nil
	stopped bool

	// onTargetChange is called with mu held.
	onTargetChange func(routeTarget)
}

func createRouter(pointerDevice *quillPointer, keyboardDevice *quillKeyboard) *router {
	pointerDevice.pressCtrl = keyboardDevice.pressCtrl
	return &router{
		pointerDevice:   pointerDevice,
		keyboardDevice:  keyboardDevice,
		target:          targetKeyboard,
		activeKeyTarget: make(map[evdev.EvCode]routeTarget),
		pressed:         make(map[evdev.EvCode]map[evdev.EvCode]bool),
		bindings:        defaultBindings,
	}
}

func (r *router) currentTime() time.Time {
	if r.now != nil {
		return r.now()
	}
	return time.Now()
}

// isPointerModeInterceptedKey returns true if the key does not type in pointer
// mode: every letter, so that a missed key types nothing, and any other bound key.
func (r *router) isPointerModeInterceptedKey(code evdev.EvCode) bool {
	_, bound := r.bindings.pointer[code]
	return bound || isLetterKey(code)
}

func isLetterKey(code evdev.EvCode) bool {
	// KEY_Q(16) through KEY_P(25)
	// KEY_A(30) through KEY_L(38)
	// KEY_Z(44) through KEY_M(50)
	if (code >= evdev.KEY_Q && code <= evdev.KEY_P) ||
		(code >= evdev.KEY_A && code <= evdev.KEY_L) ||
		(code >= evdev.KEY_Z && code <= evdev.KEY_M) {
		return true
	}
	return false
}

// isModifierKey returns true for keys that modify regular keystrokes:
// - Windows/Super & Mac Command: KEY_LEFTMETA, KEY_RIGHTMETA
// - Alt & Mac Option: KEY_LEFTALT, KEY_RIGHTALT, KEY_OPTION
// - Shift: KEY_LEFTSHIFT, KEY_RIGHTSHIFT
// - Ctrl: KEY_LEFTCTRL, KEY_RIGHTCTRL
// - Escape: KEY_ESC
// - Compose / Globe: KEY_COMPOSE
// - Fn keys & Apple/ThinkPad Fn shortcuts: KEY_FN, KEY_FN_*
func isModifierKey(code evdev.EvCode) bool {
	switch code {
	case evdev.KEY_LEFTMETA, evdev.KEY_RIGHTMETA, // Windows / Super / Mac Command
		evdev.KEY_LEFTALT, evdev.KEY_RIGHTALT, // Alt / Mac Option
		evdev.KEY_OPTION,                          // Explicit Mac Option key code in evdev
		evdev.KEY_LEFTSHIFT, evdev.KEY_RIGHTSHIFT, // Shift
		evdev.KEY_LEFTCTRL, evdev.KEY_RIGHTCTRL, // Control
		evdev.KEY_ESC,     // Escape
		evdev.KEY_COMPOSE, // Compose / Mac Globe key
		evdev.KEY_FN, evdev.KEY_FN_ESC,
		evdev.KEY_FN_F1, evdev.KEY_FN_F2, evdev.KEY_FN_F3, evdev.KEY_FN_F4,
		evdev.KEY_FN_F5, evdev.KEY_FN_F6, evdev.KEY_FN_F7, evdev.KEY_FN_F8,
		evdev.KEY_FN_F9, evdev.KEY_FN_F10, evdev.KEY_FN_F11, evdev.KEY_FN_F12,
		evdev.KEY_FN_1, evdev.KEY_FN_2, evdev.KEY_FN_D, evdev.KEY_FN_E,
		evdev.KEY_FN_F, evdev.KEY_FN_S, evdev.KEY_FN_B, evdev.KEY_FN_RIGHT_SHIFT:
		return true
	default:
		return false
	}
}

// hasHeldModifier returns true if any modifier key (Super/Command, Alt/Option, Shift, Right Ctrl, Esc, Fn, Globe)
// is currently held on the virtual keyboard device. Note that Left Ctrl is intentionally
// excluded from this check if held in pointer mode because Left Ctrl activates pointer precision mode.
func (r *router) hasHeldModifier() bool {
	for _, code := range r.keyboardDevice.heldKeys {
		if isModifierKey(code) {
			return true
		}
	}
	return false
}

func (r *router) setTarget(target routeTarget) {
	r.target = target
	if r.onTargetChange != nil {
		r.onTargetChange(target)
	}
	r.updateCue(true)
}

// expireIfIdle returns to keyboard mode after the configured time without a key press.
func (r *router) expireIfIdle(now time.Time) {
	timeout := r.bindings.timeout
	if timeout > 0 && r.target == targetPointer && !r.lastEventTime.IsZero() && now.Sub(r.lastEventTime) >= timeout {
		r.pointerDevice.flush()
		r.pointerDevice.reset()
		r.forgetKeys()
		r.setTarget(targetKeyboard)
	}
}

// armIdleTimer makes the timeout take effect on time, not at the next event,
// so that the published mode is always the one the next key will use.
func (r *router) armIdleTimer() {
	switch {
	case r.target != targetPointer || r.bindings.timeout == 0:
		if r.idleTimer != nil {
			r.idleTimer.Stop()
		}
	case r.idleTimer == nil:
		r.idleTimer = time.AfterFunc(r.bindings.timeout, func() {
			r.mu.Lock()
			defer r.mu.Unlock()
			r.expireIfIdle(r.currentTime())
		})
	default:
		r.idleTimer.Reset(r.bindings.timeout)
	}
}

// start makes the settings take effect before the first key press.
func (r *router) start() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.adoptBindings()
	r.updateCue(false)
}

// stop must be called before the devices are closed.
func (r *router) stop() {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.idleTimer != nil {
		r.idleTimer.Stop()
	}
	r.stopped = true
	r.target = targetKeyboard // makes an already-fired timer a no-op
}

func (r *router) forgetKeys() {
	r.activeKeyTarget = make(map[evdev.EvCode]routeTarget)
	r.pressed = make(map[evdev.EvCode]map[evdev.EvCode]bool)
}

// adoptBindings switches to newly applied bindings. It leaves pointer mode, so
// that no key pressed under the old bindings is released under the new ones.
func (r *router) adoptBindings() {
	if r.currentBindings == nil {
		return
	}
	b := r.currentBindings()
	if b == r.bindings {
		return
	}
	r.bindings = b
	if r.target == targetPointer {
		r.pointerDevice.flush()
		r.pointerDevice.reset()
		r.forgetKeys()
		r.setTarget(targetKeyboard)
		return
	}
	r.updateCue(false)
}

// sendToPointer translates a physical key to its action and drops unbound keys.
// When keys share an action, only the first press and last release count.
func (r *router) sendToPointer(iEvent *evdev.InputEvent) {
	action, bound := r.bindings.pointer[iEvent.Code]
	if !bound {
		return
	}
	held := r.pressed[action]
	switch iEvent.Value {
	case evPress:
		if held == nil {
			held = make(map[evdev.EvCode]bool)
			r.pressed[action] = held
		}
		held[iEvent.Code] = true
		if len(held) > 1 {
			return
		}
	case evRelease:
		delete(held, iEvent.Code)
		if len(held) > 0 {
			return
		}
	}
	translated := *iEvent
	translated.Code = action
	r.pointerDevice.handleInputEvent(&translated)
}

func (r *router) route(iEvent *evdev.InputEvent) {
	r.mu.Lock()
	defer r.mu.Unlock()
	defer r.armIdleTimer()

	now := r.currentTime()
	r.expireIfIdle(now)
	r.lastEventTime = now

	r.adoptBindings()

	if iEvent.Type == evdev.EV_KEY && r.bindings.toggle[iEvent.Code] {
		if iEvent.Value != evRelease {
			return
		}

		switch r.target {
		case targetKeyboard:
			r.keyboardDevice.flush()
			r.setTarget(targetPointer)
			r.forgetKeys()
		case targetPointer:
			r.pointerDevice.flush()
			r.setTarget(targetKeyboard)
			r.forgetKeys()
		}
		r.pointerDevice.reset()
		return
	}

	if r.target == targetPointer {
		if iEvent.Type == evdev.EV_KEY {
			// If key is currently active (already pressed), route repeats and releases
			// to the exact same device that handled the press.
			if dest, ok := r.activeKeyTarget[iEvent.Code]; ok {
				if iEvent.Value == evRelease {
					delete(r.activeKeyTarget, iEvent.Code)
				}
				if dest == targetPointer {
					r.sendToPointer(iEvent)
				} else {
					r.keyboardDevice.handleInputEvent(iEvent)
				}
				return
			}

			// For new press events:
			// In pointer mode, letters and bound keys route to pointer UNLESS a modifier
			// (Super, Alt, Shift, Ctrl, Fn, etc.) is held down on the keyboard.
			dest := targetKeyboard
			if r.isPointerModeInterceptedKey(iEvent.Code) && !r.hasHeldModifier() {
				dest = targetPointer
			}

			if iEvent.Value == evPress {
				r.activeKeyTarget[iEvent.Code] = dest
			}

			if dest == targetPointer {
				r.sendToPointer(iEvent)
			} else {
				r.keyboardDevice.handleInputEvent(iEvent)
			}
			return
		}

		r.keyboardDevice.handleInputEvent(iEvent)
		return
	}

	// Keyboard mode: route to keyboard and clear pointer tracking
	if iEvent.Type == evdev.EV_KEY {
		if iEvent.Value == evRelease {
			delete(r.activeKeyTarget, iEvent.Code)
		} else if iEvent.Value == evPress {
			r.activeKeyTarget[iEvent.Code] = targetKeyboard
		}
	}
	r.keyboardDevice.handleInputEvent(iEvent)
}

// Suppress unused import warnings if needed
var _ = slices.Backward[[]int]
