package quill

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/holoplot/go-evdev"
)

const debugEvents = false

var (
	errNoKeyboard   = errors.New("no usable keyboard")
	errKeyboardLost = errors.New("keyboard disconnected")
)

// MaxCores is how many CPU cores Quill may run on at once. Two let a key through
// while the pointer moves or memory is being cleaned up.
const MaxCores = 2

// MemoryTarget makes Go free memory harder as Quill approaches it. It is not a
// hard limit; the service has one, set higher so that this acts first.
const MemoryTarget = 48 << 20

// appliedConfigPath is the daemon's copy of the user's config.
const appliedConfigPath = "/var/lib/quill/config.toml"

const keyboardRetryInterval = time.Second

// Options configures Run.
type Options struct {
	// Daemon makes Run wait for a keyboard to appear at startup instead of
	// failing, since udev may not have set up input devices yet, and answer
	// `quill keyboard`.
	Daemon bool
}

// Run grabs the keyboard and routes its events until ctx is cancelled. If the
// keyboard is unplugged, it waits for one to come back.
func Run(ctx context.Context, opts Options) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	lock, err := acquireLock()
	if err != nil {
		return err
	}
	defer lock.Close()

	selector := newKeyboardSelector(keyboardChoicePath)
	bindings := newBindingStore(appliedConfigPath)
	speed := newPointerSpeed(speedPath)
	mode := &stateFile{path: ModeFilePath}
	if opts.Daemon {
		mode.publish(modeOff)
		if err := serveControl(ctx, ControlSocketPath, controller{selector, bindings, speed}); err != nil {
			log.Printf("changing settings is unavailable: %v", err)
		}
	}

	wait := opts.Daemon
	announced := false
	for {
		kb, device, err := openKeyboard(selector)
		switch {
		case err == nil:
			announced = false
			log.Printf("using keyboard: %s", kb.Name)
			selector.setActive(kb.ID)
			switched, err := runUntilSwitch(ctx, selector, kb, device, mode, bindings, speed)
			selector.setActive("")
			if switched && ctx.Err() == nil {
				continue
			}
			mode.publish(modeOff)
			switch {
			case ctx.Err() != nil:
				return nil
			case errors.Is(err, errKeyboardLost) || isErrno(err, syscall.ENODEV):
				log.Println(err)
				wait = true
			case opts.Daemon && selector.markBroken(kb.ID):
				log.Printf("cannot use the chosen keyboard, falling back: %v", err)
				continue
			default:
				return err
			}
		case wait && errors.Is(err, errNoKeyboard):
			if !announced {
				log.Printf("waiting for a keyboard: %v", err)
				announced = true
			}
		default:
			return fmt.Errorf("failed to read your keyboard, got: %w", err)
		}

		select {
		case <-ctx.Done():
			return nil
		case <-time.After(keyboardRetryInterval):
		}
	}
}

// runUntilSwitch runs a session until it ends or another keyboard should be used.
func runUntilSwitch(ctx context.Context, selector *keyboardSelector, kb Keyboard, device *evdev.InputDevice, mode *stateFile, bindings *bindingStore, speed *pointerSpeed) (switched bool, err error) {
	sessionCtx, end := context.WithCancel(ctx)
	defer end()

	result := make(chan bool, 1)
	go func() {
		switching := selector.waitForSwitch(sessionCtx, kb.ID, inputDevicesFingerprint)
		result <- switching
		end()
	}()

	err = runSession(sessionCtx, device, mode, bindings, speed)
	end()
	return <-result, err
}

// runSession owns systemKeyboard and closes it before returning.
func runSession(ctx context.Context, systemKeyboard *evdev.InputDevice, mode *stateFile, bindings *bindingStore, speed *pointerSpeed) error {
	// Closing also releases the grab, and wakes a pending read.
	var closeOnce sync.Once
	closeKeyboard := func() {
		closeOnce.Do(func() {
			if err := systemKeyboard.Close(); err != nil {
				log.Printf("failed to close the keyboard: %v", err)
			}
		})
	}
	defer closeKeyboard()

	qKeyboard, err := createQuillKeyboard(systemKeyboard)
	if err != nil {
		return fmt.Errorf("failed to create quill keyboard, got: %w", err)
	}
	defer func() {
		if err := qKeyboard.close(); err != nil {
			fmt.Printf("failed to close quill keyboard: %v\n", err)
		}
	}()

	cue := newModeCue()
	qPointer, err := createQuillPointer(speed, cue)
	if err != nil {
		return fmt.Errorf("failed to create quill pointer, got: %w", err)
	}
	defer func() {
		if err := qPointer.close(); err != nil {
			fmt.Printf("failed to close quill pointer: %v\n", err)
		}
	}()

	r := createRouter(qPointer, qKeyboard)
	cue.hide = r.hidePointerNow
	r.modeCue = cue
	r.currentBindings = bindings.current.Load

	waitForKeyRelease(ctx, systemKeyboard)
	if err := systemKeyboard.Grab(); err != nil {
		if isErrno(err, syscall.EBUSY) {
			return fmt.Errorf("another program has already grabbed your keyboard; is quill.service running? %w", err)
		}
		return fmt.Errorf("failed to grab your keyboard, got: %w", err)
	}
	if err := systemKeyboard.NonBlock(); err != nil {
		return fmt.Errorf("failed to set your keyboard to non block: %w", err)
	}

	stopWatcher := make(chan struct{}, 1)
	defer func() {
		close(stopWatcher)
	}()

	go func() {
		select {
		case <-ctx.Done():
			closeKeyboard()
		case <-stopWatcher:
		}
	}()

	r.onTargetChange = func(target routeTarget) {
		mode.publish(target.modeName())
		if target == targetPointer {
			speed.requestApply()
		}
	}
	mode.publish(targetKeyboard.modeName())
	defer r.stop()
	r.start()

	return pumpEvents(ctx, systemKeyboard, r.route)
}

type eventReader interface {
	ReadOne() (*evdev.InputEvent, error)
}

// pumpEvents forwards events until ctx is cancelled (nil) or the device can no
// longer be read (errKeyboardLost).
func pumpEvents(ctx context.Context, reader eventReader, route func(*evdev.InputEvent)) error {
	for ctx.Err() == nil {
		inputEvent, err := reader.ReadOne()
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			if errors.Is(err, syscall.EINTR) || errors.Is(err, syscall.EAGAIN) {
				continue
			}
			return fmt.Errorf("%w: %w", errKeyboardLost, err)
		}

		if debugEvents {
			fmt.Printf("input event received from system keyboard: %+v\n", inputEvent)
		}

		route(inputEvent)
	}
	return nil
}

// isErrno is errors.Is for errors that may come from the evdev library, which
// passes on only the text of the kernel's errors.
func isErrno(err error, errno syscall.Errno) bool {
	return err != nil && (errors.Is(err, errno) || strings.HasSuffix(err.Error(), errno.Error()))
}

func openKeyboard(selector *keyboardSelector) (Keyboard, *evdev.InputDevice, error) {
	kb, err := selector.pick()
	if err != nil {
		return Keyboard{}, nil, err
	}
	device, err := evdev.Open(kb.path)
	if errors.Is(err, os.ErrNotExist) || isErrno(err, syscall.ENODEV) {
		return Keyboard{}, nil, fmt.Errorf("%w: %s went away", errNoKeyboard, kb.Name)
	}
	if err != nil {
		return Keyboard{}, nil, fmt.Errorf("failed to open %s at %s, got: %w", kb.Name, kb.path, err)
	}
	return kb, device, nil
}
