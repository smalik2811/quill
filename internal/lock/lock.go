// Package lock lets one process at a time hold a lock file. The kernel drops
// the lock when the process ends, however it ends, so it can never be stale.
package lock

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

// Open file description locks, from fcntl(2). They can be queried without
// taking them, so checking never gets in the way of a process that wants one.
const (
	ofdGetLock = 36 // F_OFD_GETLK
	ofdSetLock = 37 // F_OFD_SETLK
)

// HeldError means another process holds the lock.
type HeldError struct {
	Holder string // what the holder said about itself; may be empty
}

func (e HeldError) Error() string { return "locked by " + e.Holder }

func wholeFile() *syscall.Flock_t {
	return &syscall.Flock_t{Type: syscall.F_WRLCK, Whence: io.SeekStart}
}

// Acquire takes the lock without waiting, and keeps it until the returned file
// is closed. holder describes this process to others.
func Acquire(path, holder string) (*os.File, error) {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	// Private, because anyone who can open the file could take the lock.
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return nil, err
	}
	if err := take(f, dir, holder); err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}

func take(f *os.File, dir, holder string) error {
	err := syscall.FcntlFlock(f.Fd(), ofdSetLock, wholeFile())
	if errors.Is(err, syscall.EAGAIN) || errors.Is(err, syscall.EACCES) {
		return HeldError{readHolder(f)}
	}
	if err != nil {
		return fmt.Errorf("cannot lock %s: %w", f.Name(), err)
	}

	// A file made by root must stay usable for the owner of the directory.
	if os.Geteuid() == 0 {
		info, err := os.Stat(dir)
		if err != nil {
			return err
		}
		if owner, ok := info.Sys().(*syscall.Stat_t); ok {
			if err := f.Chown(int(owner.Uid), int(owner.Gid)); err != nil {
				return err
			}
		}
	}
	if err := f.Truncate(0); err != nil {
		return err
	}
	_, err = f.WriteAt([]byte(holder+"\n"), 0)
	return err
}

func readHolder(f *os.File) string {
	buf := make([]byte, 100)
	n, _ := f.ReadAt(buf, 0)
	return strings.TrimSpace(string(buf[:n]))
}

// Check returns a HeldError if the lock is held. It returns nil if this user
// may not look at the lock.
func Check(path string) error {
	f, err := os.OpenFile(path, os.O_RDWR|syscall.O_NOFOLLOW, 0)
	if errors.Is(err, os.ErrNotExist) || errors.Is(err, os.ErrPermission) {
		return nil
	}
	if err != nil {
		return err
	}
	defer f.Close()
	lock := wholeFile()
	if err := syscall.FcntlFlock(f.Fd(), ofdGetLock, lock); err != nil {
		return fmt.Errorf("cannot check %s: %w", path, err)
	}
	if lock.Type == syscall.F_UNLCK {
		return nil
	}
	return HeldError{readHolder(f)}
}
