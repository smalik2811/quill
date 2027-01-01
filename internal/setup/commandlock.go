package setup

import (
	"errors"
	"fmt"
	"os"

	"github.com/smalik2811/quill/internal/lock"
)

// commandLockPath is outside /run/quill, which uninstalling deletes and the
// service may write to.
const commandLockPath = "/run/quill-command.lock"

// Exclusively runs a command that changes the installation, unless another one
// is running. check says whether the command makes sense. It runs first, so
// that nobody is asked for a password in vain, and again under the lock, since
// another command may have just finished.
func Exclusively(command string, check, do func() error) error {
	if err := check(); err != nil {
		return err
	}
	if err := RequireRoot(command); err != nil {
		return err
	}
	return underLock(commandLockPath, command, check, do)
}

func underLock(path, command string, check, do func() error) error {
	f, err := lock.Acquire(path, fmt.Sprintf("quill %s, process %d", command, os.Getpid()))
	if held, ok := errors.AsType[lock.HeldError](err); ok {
		return fmt.Errorf("another command is still running (%s); try again when it has finished", held.Holder)
	}
	if err != nil {
		return err
	}
	defer f.Close()
	if err := check(); err != nil {
		return err
	}
	return do()
}
