package quill

import (
	"errors"
	"fmt"
	"log"
	"math"
	"os"
	"strconv"
	"strings"
	"sync"
)

// speedPath remembers the pointer speed across restarts.
const speedPath = "/var/lib/quill/speed"

// Pointer speeds are percentages of the normal speed. The limits keep the
// result inside the range Hyprland accepts.
const (
	NormalSpeed = 100
	MinSpeed    = 10
	MaxSpeed    = 160
)

// normalSensitivity is Hyprland's sensitivity, from -1 to 1, at NormalSpeed.
// With the flat profile, the pointer moves 1 + sensitivity times as far as
// Quill asks.
const normalSensitivity = 0.2

func sensitivityFor(percent int) float64 {
	s := (1+normalSensitivity)*float64(percent)/NormalSpeed - 1
	return math.Round(s*1000) / 1000
}

func checkSpeed(percent int) error {
	if percent < MinSpeed || percent > MaxSpeed {
		return fmt.Errorf("the speed must be from %d to %d; %d is normal", MinSpeed, MaxSpeed, NormalSpeed)
	}
	return nil
}

// pointerSpeed holds the speed the user chose.
type pointerSpeed struct {
	file  string
	apply chan struct{} // tells the Hyprland client to check its settings

	mu      sync.Mutex
	percent int
}

func newPointerSpeed(file string) *pointerSpeed {
	s := &pointerSpeed{file: file, apply: make(chan struct{}, 1), percent: NormalSpeed}
	data, err := os.ReadFile(file)
	if errors.Is(err, os.ErrNotExist) {
		return s
	}
	if err == nil {
		var percent int
		if percent, err = strconv.Atoi(strings.TrimSpace(string(data))); err == nil {
			err = checkSpeed(percent)
		}
		if err == nil {
			s.percent = percent
		}
	}
	if err != nil {
		log.Printf("cannot read the saved speed, using %d: %v", NormalSpeed, err)
	}
	return s
}

func (s *pointerSpeed) get() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.percent
}

func (s *pointerSpeed) set(percent int) error {
	if err := checkSpeed(percent); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := saveFile(s.file, strconv.Itoa(percent)+"\n"); err != nil {
		return fmt.Errorf("cannot save the speed: %w", err)
	}
	s.percent = percent
	s.requestApply()
	return nil
}

// requestApply never blocks: one waiting request is enough.
func (s *pointerSpeed) requestApply() {
	select {
	case s.apply <- struct{}{}:
	default:
	}
}
