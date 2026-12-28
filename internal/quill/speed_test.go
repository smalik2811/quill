package quill

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSpeed_IsRememberedAndChecked(t *testing.T) {
	file := filepath.Join(t.TempDir(), "state", "speed")
	s := newPointerSpeed(file)
	if s.get() != NormalSpeed {
		t.Errorf("starts at %d", s.get())
	}
	if err := s.set(130); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []int{0, -20, MinSpeed - 1, MaxSpeed + 1} {
		if s.set(bad) == nil {
			t.Errorf("accepted %d", bad)
		}
	}
	if got := newPointerSpeed(file).get(); got != 130 {
		t.Errorf("after a restart: %d, want 130", got)
	}
	for _, damaged := range []string{"", "fast", "9999"} {
		if err := os.WriteFile(file, []byte(damaged), 0o600); err != nil {
			t.Fatal(err)
		}
		if got := newPointerSpeed(file).get(); got != NormalSpeed {
			t.Errorf("a file with %q gave %d", damaged, got)
		}
	}
}

func TestSpeed_SensitivityStaysInHyprlandsRange(t *testing.T) {
	if got := sensitivityFor(NormalSpeed); got != normalSensitivity {
		t.Errorf("normal = %v, want %v", got, normalSensitivity)
	}
	for p := MinSpeed; p <= MaxSpeed; p++ {
		if s := sensitivityFor(p); s < -1 || s > 1 {
			t.Errorf("%d%% gives %v", p, s)
		}
	}
}
