package lock

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

const lockHelperEnv = "QUILL_LOCK_TEST_PATH"

// TestLockHelper holds the lock in another process until it is killed.
func TestLockHelper(t *testing.T) {
	path := os.Getenv(lockHelperEnv)
	if path == "" {
		t.Skip("only runs as part of TestLock")
	}
	if _, err := Acquire(path, fmt.Sprintf("process %d", os.Getpid())); err != nil {
		t.Fatal(err)
	}
	fmt.Println("locked")
	select {}
}

func TestLock_OnlyOneProcess(t *testing.T) {
	path := filepath.Join(t.TempDir(), "run", "lock")
	if err := Check(path); err != nil {
		t.Errorf("no lock file yet: %v", err)
	}

	other := exec.Command(os.Args[0], "-test.run=^TestLockHelper$")
	other.Env = append(os.Environ(), lockHelperEnv+"="+path)
	out, err := other.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := other.Start(); err != nil {
		t.Fatal(err)
	}
	defer other.Process.Kill()
	if line, _ := bufio.NewReader(out).ReadString('\n'); line != "locked\n" {
		t.Fatalf("helper said %q", line)
	}

	want := HeldError{fmt.Sprintf("process %d", other.Process.Pid)}
	_, lockErr := Acquire(path, fmt.Sprintf("process %d", os.Getpid()))
	for _, err := range []error{lockErr, Check(path)} {
		if err != want {
			t.Errorf("err = %v, want %v", err, want)
		}
	}

	// Even a killed process leaves nothing that blocks the next one.
	_ = other.Process.Kill()
	_ = other.Wait()
	if err := Check(path); err != nil {
		t.Errorf("after kill: %v", err)
	}
	f, err := Acquire(path, fmt.Sprintf("process %d", os.Getpid()))
	if err != nil {
		t.Fatal(err)
	}
	if err := Check(path); !errors.As(err, new(HeldError)) {
		t.Errorf("own lock is not visible: %v", err)
	}
	if info, _ := f.Stat(); info.Mode().Perm() != 0o600 {
		t.Errorf("mode = %v; others could lock Quill out", info.Mode().Perm())
	}
	f.Close()
	if err := Check(path); err != nil {
		t.Errorf("after close: %v", err)
	}
}
