package quill

import (
	"errors"
	"fmt"
	"os"

	"github.com/smalik2811/quill/internal/lock"
)

// lockPath is locked by the one copy of Quill that may run.
const lockPath = "/run/quill/lock"

// ErrAlreadyRunning means another copy of Quill is running.
var ErrAlreadyRunning = errors.New("another copy of Quill is already running")

// acquireLock makes this the only running copy until the file is closed.
func acquireLock() (*os.File, error) {
	f, err := lock.Acquire(lockPath, fmt.Sprintf("process %d", os.Getpid()))
	return f, alreadyRunning(err)
}

// CheckNotRunning returns ErrAlreadyRunning if a copy of Quill is running. Only
// root and the service can tell; for others it returns nil.
func CheckNotRunning() error { return alreadyRunning(lock.Check(lockPath)) }

func alreadyRunning(err error) error {
	if held, ok := errors.AsType[lock.HeldError](err); ok {
		return fmt.Errorf("%w (%s)", ErrAlreadyRunning, held.Holder)
	}
	return err
}
