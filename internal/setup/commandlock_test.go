package setup

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"
)

func TestUnderLock(t *testing.T) {
	path := filepath.Join(t.TempDir(), "lock")
	ok := func() error { return nil }

	// start, while upgrade is running
	err := underLock(path, "upgrade", ok, func() error {
		err := underLock(path, "start", ok, func() error {
			t.Error("start ran during upgrade")
			return nil
		})
		if err == nil || !strings.Contains(err.Error(), "quill upgrade, process ") {
			t.Errorf("err = %v, want it to name the running command", err)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	// The lock is free again, also after a failure.
	boom := errors.New("boom")
	if err := underLock(path, "stop", ok, func() error { return boom }); err != boom {
		t.Errorf("err = %v, want boom", err)
	}
	ran := false
	if err := underLock(path, "start", ok, func() error { ran = true; return nil }); err != nil || !ran {
		t.Errorf("ran = %v, err = %v", ran, err)
	}

	// The state changed while getting the lock.
	done := NothingToDo("already done")
	err = underLock(path, "start", func() error { return done }, func() error {
		t.Error("ran although there was nothing to do")
		return nil
	})
	if err != done {
		t.Errorf("err = %v, want %v", err, done)
	}
}
