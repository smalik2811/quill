package quill

import (
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sync"
)

// ModeFilePath holds the current mode for status bars: "keyboard", "pointer",
// or "off" when no keyboard is grabbed. Trailing whitespace is padding.
const ModeFilePath = "/run/quill/mode"

const modeOff = "off"

// HyprlandFilePath says whether the daemon has reached Hyprland, for `quill status`.
const HyprlandFilePath = "/run/quill/hyprland"

// HyprlandConnected is the content of HyprlandFilePath while connected.
const HyprlandConnected = "connected"

func (t routeTarget) modeName() string {
	if t == targetPointer {
		return "pointer"
	}
	return "keyboard"
}

// stateFile publishes one short word or phrase. It is a convenience, so failures
// are logged once and never interrupt input handling.
type stateFile struct {
	path     string
	warnOnce sync.Once
}

// stateWidth fits the longest value, "not connected".
const stateWidth = 13

func (m *stateFile) publish(value string) {
	if err := m.write(value); err != nil {
		m.warnOnce.Do(func() { log.Printf("cannot publish state: %v", err) })
	}
}

// write overwrites the file in place with fixed-length content, so watchers
// keep their inode and never observe an empty or partial file.
func (m *stateFile) write(value string) error {
	if err := os.MkdirAll(filepath.Dir(m.path), 0o755); err != nil {
		return err
	}
	f, err := os.OpenFile(m.path, os.O_WRONLY|os.O_CREATE, 0o644)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = f.WriteAt(fmt.Appendf(nil, "%-*s\n", stateWidth, value), 0)
	return err
}
