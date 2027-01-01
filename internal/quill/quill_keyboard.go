package quill

import (
	"errors"
	"fmt"
	"slices"

	"github.com/holoplot/go-evdev"
)

type quillKeyboard struct {
	virtualDevice
}

func createQuillKeyboard(sourceKeyboard *evdev.InputDevice) (*quillKeyboard, error) {
	keyboardName := "Quill Keyboard"
	sKbName, _ := sourceKeyboard.Name()

	id, err := sourceKeyboard.InputID()
	if err != nil {
		return nil, fmt.Errorf("failed to identify the user keyboard %s: %w", sKbName, err)
	}
	// Everything the real keyboard can do, and the key for the pointer cue.
	capabilities := map[evdev.EvType][]evdev.EvCode{}
	for _, t := range sourceKeyboard.CapableTypes() {
		capabilities[t] = sourceKeyboard.CapableEvents(t)
	}
	if !slices.Contains(capabilities[evdev.EV_KEY], cueKey) {
		capabilities[evdev.EV_KEY] = append(capabilities[evdev.EV_KEY], cueKey)
	}

	qKeyboard, err := evdev.CreateDevice(keyboardName, id, capabilities)
	if err != nil {
		return nil, fmt.Errorf("failed to clone the user keyboard %s: %w", sKbName, err)
	}

	return &quillKeyboard{
		virtualDevice: virtualDevice{
			eventWriter: qKeyboard,
			heldKeys:    []evdev.EvCode{},
			closeFn: func() error {
				return errors.Join(evdev.DestroyDevice(qKeyboard), qKeyboard.Close())
			},
		},
	}, nil
}

func (k *quillKeyboard) handleInputEvent(iEvent *evdev.InputEvent) {
	k.updateHeldKeys(iEvent)
	k.WriteOne(iEvent)
}

// pressCtrl holds Ctrl for zooming. It bypasses heldKeys, which stands for keys
// the user holds: with a modifier among them, keys no longer move the pointer.
func (k *quillKeyboard) pressCtrl(down bool) {
	if slices.Contains(k.heldKeys, evdev.KEY_LEFTCTRL) {
		return // the user holds it themselves
	}
	value := evRelease
	if down {
		value = evPress
	}
	k.WriteOne(&evdev.InputEvent{Type: evdev.EV_KEY, Code: evdev.KEY_LEFTCTRL, Value: value})
	k.WriteOne(syncEvent)
}
