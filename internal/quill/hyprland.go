package quill

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/holoplot/go-evdev"
)

type EdgeDistanceProvider interface {
	DistanceToEdge(code evdev.EvCode) (distance float64, totalDim float64, ok bool)
}

type hyprlandMonitor struct {
	ID      int     `json:"id"`
	X       float64 `json:"x"`
	Y       float64 `json:"y"`
	Width   float64 `json:"width"`
	Height  float64 `json:"height"`
	Scale   float64 `json:"scale"`
	Focused bool    `json:"focused"`
}

type hyprlandCursorPos struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
}

// HyprlandClient talks to the Hyprland instance of the active session. Hyprland
// may start after Quill, restart, or belong to a different user after a session
// switch, so refresh must be called periodically to keep socketPath current.
type HyprlandClient struct {
	sockMu      sync.Mutex
	socketPath  string
	queryFailed bool // set when a query fails, so refresh re-probes the socket

	mu       sync.Mutex
	monitors []hyprlandMonitor
	lastMon  time.Time

	speed *pointerSpeed
	cue   *modeCue // may be nil
}

const (
	runUserDir   = "/run/user"
	seatFilePath = "/run/systemd/seats/seat0"
)

// hyprlandSocketCandidates lists the sockets Quill may use, best first.
func hyprlandSocketCandidates() []string {
	// 1. Running inside the user's own session
	his := os.Getenv("HYPRLAND_INSTANCE_SIGNATURE")
	xdg := os.Getenv("XDG_RUNTIME_DIR")
	if his != "" && xdg != "" {
		sock := filepath.Join(xdg, "hypr", his, ".socket.sock")
		if _, err := os.Stat(sock); err == nil {
			return []string{sock}
		}
	}

	// 2. Under sudo, use the invoking user's session
	if sudoUID := os.Getenv("SUDO_UID"); sudoUID != "" {
		if socks := hyprlandSocketsFor(runUserDir, sudoUID); len(socks) > 0 {
			return socks
		}
	}

	// 3. As a system service, follow whoever is active on the seat. If the
	// active user has no Hyprland, do not fall through to someone else's.
	if data, err := os.ReadFile(seatFilePath); err == nil {
		if uid := parseActiveUID(string(data)); uid != "" {
			return hyprlandSocketsFor(runUserDir, uid)
		}
	}

	// 4. No seat information (e.g. no systemd-logind)
	return hyprlandSocketsFor(runUserDir, "*")
}

// hyprlandSocketsFor finds the sockets of one user, or of all with uid "*".
//
// The daemon may list hypr/ but only pass through the directories above and
// below it, so each path is built and tested. A single Glob over the whole path
// would try to list those directories and silently find nothing.
func hyprlandSocketsFor(runDir, uid string) []string {
	users, _ := filepath.Glob(filepath.Join(runDir, uid))
	var socks []string
	for _, user := range users {
		hypr := filepath.Join(user, "hypr")
		instances, _ := os.ReadDir(hypr)
		for _, instance := range instances {
			sock := filepath.Join(hypr, instance.Name(), ".socket.sock")
			if _, err := os.Stat(sock); err == nil {
				socks = append(socks, sock)
			}
		}
	}
	slices.Reverse(socks)
	return socks
}

// parseActiveUID extracts ACTIVE_UID from logind's seat state file. This is the
// file sd_seat_get_active(3) reads; its format is not a stable API, so callers
// must cope with an empty result.
func parseActiveUID(seat string) string {
	for line := range strings.Lines(seat) {
		if uid, ok := strings.CutPrefix(strings.TrimSpace(line), "ACTIVE_UID="); ok {
			return uid
		}
	}
	return ""
}

// NewHyprlandClient returns a client that is unconnected until refresh finds a socket.
func NewHyprlandClient(speed *pointerSpeed) *HyprlandClient {
	return &HyprlandClient{speed: speed}
}

// refresh re-evaluates which socket to use. It returns true when the client has
// switched to a new Hyprland instance.
func (h *HyprlandClient) refresh(candidates []string) bool {
	h.sockMu.Lock()
	current, failed := h.socketPath, h.queryFailed
	h.sockMu.Unlock()

	if current != "" && !failed && slices.Contains(candidates, current) {
		return false
	}

	// A crashed Hyprland leaves its socket file behind, so require a reply.
	next := ""
	for _, sock := range candidates {
		if _, err := querySocket(sock, "j/cursorpos"); err == nil {
			next = sock
			break
		}
	}

	h.sockMu.Lock()
	h.socketPath, h.queryFailed = next, false
	h.sockMu.Unlock()

	if next == current {
		return false
	}

	h.mu.Lock()
	h.monitors = nil
	h.mu.Unlock()
	return next != ""
}

func (h *HyprlandClient) linkState() string {
	h.sockMu.Lock()
	defer h.sockMu.Unlock()
	if h.socketPath == "" {
		return "not connected"
	}
	return HyprlandConnected
}

const hyprlandRefreshInterval = 2 * time.Second

// watch keeps the client connected to the active session's Hyprland until ctx ends.
func (h *HyprlandClient) watch(ctx context.Context) {
	ticker := time.NewTicker(hyprlandRefreshInterval)
	defer ticker.Stop()
	link := &stateFile{path: HyprlandFilePath}
	var cueWake chan struct{} // never ready if there is no cue
	if h.cue != nil {
		cueWake = h.cue.wake
		defer func() {
			h.cue.set(cueOff, false)
			h.applyCue()
		}()
	}
	last := ""
	for {
		if h.refresh(hyprlandSocketCandidates()) {
			h.logPointerSettings()
			h.applyCue()
		}
		if state := h.linkState(); state != last {
			log.Printf("Hyprland: %s", state)
			link.publish(state)
			last = state
		}
		select {
		case <-ctx.Done():
			return
		case <-h.speed.apply:
			// The speed changed, or pointer mode began and a reload may have
			// dropped the settings. Checking for that on a timer instead would
			// send commands while the pointer moves.
			h.logPointerSettings()
		case <-cueWake:
			h.applyCue()
		case <-ticker.C:
		}
	}
}

func (h *HyprlandClient) sendCommand(cmd string) ([]byte, error) {
	if h == nil {
		return nil, fmt.Errorf("hyprland client is nil")
	}

	h.sockMu.Lock()
	sock := h.socketPath
	h.sockMu.Unlock()
	if sock == "" {
		return nil, fmt.Errorf("not connected to hyprland")
	}

	data, err := querySocket(sock, cmd)
	if err != nil {
		h.sockMu.Lock()
		if h.socketPath == sock {
			h.queryFailed = true
		}
		h.sockMu.Unlock()
	}
	return data, err
}

func querySocket(sock, cmd string) ([]byte, error) {
	conn, err := net.DialTimeout("unix", sock, 20*time.Millisecond)
	if err != nil {
		return nil, err
	}
	defer conn.Close()

	_ = conn.SetDeadline(time.Now().Add(50 * time.Millisecond))

	if _, err := conn.Write([]byte(cmd)); err != nil {
		return nil, err
	}

	return io.ReadAll(conn)
}

func (h *HyprlandClient) getMonitors() ([]hyprlandMonitor, error) {
	if h == nil {
		return nil, fmt.Errorf("hyprland client is nil")
	}

	h.mu.Lock()
	defer h.mu.Unlock()

	if len(h.monitors) > 0 && time.Since(h.lastMon) < 2*time.Second {
		return h.monitors, nil
	}

	data, err := h.sendCommand("j/monitors")
	if err != nil {
		return nil, err
	}

	var mons []hyprlandMonitor
	if err := json.Unmarshal(data, &mons); err != nil {
		return nil, err
	}

	h.monitors = mons
	h.lastMon = time.Now()
	return mons, nil
}

func (h *HyprlandClient) getCursorPos() (hyprlandCursorPos, error) {
	if h == nil {
		return hyprlandCursorPos{}, fmt.Errorf("hyprland client is nil")
	}

	data, err := h.sendCommand("j/cursorpos")
	if err != nil {
		return hyprlandCursorPos{}, err
	}

	var pos hyprlandCursorPos
	if err := json.Unmarshal(data, &pos); err != nil {
		return hyprlandCursorPos{}, err
	}
	return pos, nil
}

// getActiveMonitor determines which monitor is currently under the cursor or focused.
func (h *HyprlandClient) getActiveMonitor() (*hyprlandMonitor, error) {
	if h == nil {
		return nil, fmt.Errorf("hyprland client is nil")
	}

	mons, err := h.getMonitors()
	if err != nil || len(mons) == 0 {
		return nil, err
	}

	cursor, err := h.getCursorPos()
	if err == nil {
		for i := range mons {
			m := &mons[i]
			scale := m.Scale
			if scale <= 0 {
				scale = 1
			}
			w := m.Width / scale
			ht := m.Height / scale
			if cursor.X >= m.X && cursor.X < m.X+w && cursor.Y >= m.Y && cursor.Y < m.Y+ht {
				return m, nil
			}
		}
	}

	for i := range mons {
		if mons[i].Focused {
			return &mons[i], nil
		}
	}

	return &mons[0], nil
}

func (h *HyprlandClient) DistanceToEdge(code evdev.EvCode) (distance float64, totalDim float64, ok bool) {
	if h == nil {
		return 0, 0, false
	}

	cursor, err := h.getCursorPos()
	if err != nil {
		return 0, 0, false
	}

	activeMon, err := h.getActiveMonitor()
	if err != nil || activeMon == nil {
		return 0, 0, false
	}

	scale := activeMon.Scale
	if scale <= 0 {
		scale = 1
	}
	logW := activeMon.Width / scale
	logH := activeMon.Height / scale
	minX := activeMon.X
	maxX := activeMon.X + logW
	minY := activeMon.Y
	maxY := activeMon.Y + logH

	switch code {
	case evdev.KEY_L: // moving right
		distance = maxX - cursor.X
		totalDim = logW
	case evdev.KEY_H: // moving left
		distance = cursor.X - minX
		totalDim = logW
	case evdev.KEY_J: // moving down
		distance = maxY - cursor.Y
		totalDim = logH
	case evdev.KEY_K: // moving up
		distance = cursor.Y - minY
		totalDim = logH
	default:
		return 0, 0, false
	}

	if distance < 0 {
		distance = 0
	}
	return distance, totalDim, true
}

// ScreenScaleFactor returns the relative scale factor of the active screen compared
// to a standard 1080p display (1920 logical width). This ensures traversal time across
// the display remains consistent regardless of resolution or fractional scaling.
func (h *HyprlandClient) ScreenScaleFactor() float64 {
	if h == nil {
		return 1.0
	}

	activeMon, err := h.getActiveMonitor()
	if err != nil || activeMon == nil {
		return 1.0
	}

	scale := activeMon.Scale
	if scale <= 0 {
		scale = 1.0
	}
	logW := activeMon.Width / scale
	if logW <= 0 {
		return 1.0
	}

	// Reference baseline: 1920 logical width
	factor := logW / 1920.0
	if factor < 0.5 {
		factor = 0.5
	} else if factor > 3.0 {
		factor = 3.0
	}
	return factor
}

func (h *HyprlandClient) logPointerSettings() {
	if h.linkState() != HyprlandConnected {
		return // done on connecting
	}
	if err := h.configurePointer(); err != nil {
		log.Printf("the pointer may feel too fast or slow: %v", err)
	}
}

// configurePointer gives Quill's pointer the chosen speed, whatever the user's
// mouse settings are. The Lua variable disappears when Hyprland's config is
// reloaded, as the settings do, so this does nothing while they are in place.
func (h *HyprlandClient) configurePointer() error {
	reply, err := h.sendCommand(fmt.Sprintf(`eval if quill_pointer_sensitivity ~= %[1]v then `+
		`hl.device({ name = "quill-pointer", accel_profile = "flat", sensitivity = %[1]v }) `+
		`quill_pointer_sensitivity = %[1]v end`, sensitivityFor(h.speed.get())))
	if err != nil {
		return err
	}
	if answer := strings.TrimSpace(string(reply)); answer != "ok" {
		return fmt.Errorf("Hyprland refused the pointer settings: %s", answer)
	}
	return nil
}
