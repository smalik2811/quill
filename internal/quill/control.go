package quill

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"syscall"
	"time"
)

// ControlSocketPath is where the daemon answers commands such as `quill keyboard`.
const ControlSocketPath = "/run/quill/control.sock"

const controlTimeout = 5 * time.Second

type controlRequest struct {
	Command string `json:"command"` // list, select, config, configure, speed or set-speed
	ID      string `json:"id,omitempty"`
	Config  string `json:"config,omitempty"`
	Speed   int    `json:"speed,omitempty"`
}

// KeyboardList is the answer to list and select.
type KeyboardList struct {
	Automatic bool       `json:"automatic"`
	Keyboards []Keyboard `json:"keyboards"`
}

type controlReply struct {
	KeyboardList
	Config string `json:"config,omitempty"`
	Speed  int    `json:"speed,omitempty"`
	Error  string `json:"error,omitempty"`
}

// unknownCommand is also what older daemons answer, so its text must not change.
const unknownCommand = "unknown command"

// maxRequestSize leaves room for a config file with plenty of comments.
const maxRequestSize = 256 << 10

type controller struct {
	keyboards *keyboardSelector
	bindings  *bindingStore
	speed     *pointerSpeed
}

// serveControl answers requests until ctx ends.
func serveControl(ctx context.Context, path string, c controller) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	if conn, err := net.DialTimeout("unix", path, time.Second); err == nil {
		conn.Close()
		return errors.New("another Quill is already running")
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		return err
	}
	// Anyone may connect; mayControl decides who is answered.
	if err := os.Chmod(path, 0o666); err != nil {
		listener.Close()
		return err
	}

	context.AfterFunc(ctx, func() { listener.Close() })
	go func() {
		for {
			conn, err := listener.AcceptUnix()
			if err != nil {
				if ctx.Err() == nil {
					log.Printf("control socket stopped: %v", err)
				}
				return
			}
			go handleControl(conn, c)
		}
	}()
	return nil
}

func handleControl(conn *net.UnixConn, c controller) {
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(controlTimeout))

	reply := func() controlReply {
		if !mayControl(conn) {
			return controlReply{Error: "only the user at the screen can do this"}
		}
		var req controlRequest
		if err := json.NewDecoder(io.LimitReader(conn, maxRequestSize)).Decode(&req); err != nil {
			return controlReply{Error: "invalid request"}
		}
		return c.answer(req)
	}()
	_ = json.NewEncoder(conn).Encode(reply)
}

func (c controller) answer(req controlRequest) controlReply {
	switch req.Command {
	case "list":
	case "select":
		if err := c.keyboards.choose(req.ID); err != nil {
			return controlReply{Error: err.Error()}
		}
	case "config":
		return controlReply{Config: c.bindings.config()}
	case "configure":
		if err := c.bindings.apply(req.Config); err != nil {
			return controlReply{Error: err.Error()}
		}
		return controlReply{Config: c.bindings.config()}
	case "speed":
		return controlReply{Speed: c.speed.get()}
	case "set-speed":
		if err := c.speed.set(req.Speed); err != nil {
			return controlReply{Error: err.Error()}
		}
		return controlReply{Speed: c.speed.get()}
	default:
		return controlReply{Error: unknownCommand}
	}
	keyboards, automatic, err := c.keyboards.list()
	if err != nil {
		return controlReply{Error: err.Error()}
	}
	return controlReply{KeyboardList: KeyboardList{Automatic: automatic, Keyboards: keyboards}}
}

// mayControl admits root, the daemon's own user, and whoever is at the screen.
func mayControl(conn *net.UnixConn) bool {
	raw, err := conn.SyscallConn()
	if err != nil {
		return false
	}
	var cred *syscall.Ucred
	var credErr error
	if err := raw.Control(func(fd uintptr) {
		cred, credErr = syscall.GetsockoptUcred(int(fd), syscall.SOL_SOCKET, syscall.SO_PEERCRED)
	}); err != nil || credErr != nil {
		return false
	}
	seat, _ := os.ReadFile(seatFilePath)
	return uidMayControl(cred.Uid, uint32(os.Geteuid()), parseActiveUID(string(seat)))
}

func uidMayControl(uid, self uint32, activeUID string) bool {
	return uid == 0 || uid == self || strconv.FormatUint(uint64(uid), 10) == activeUID
}

// Keyboards asks the running daemon for the connected keyboards.
func Keyboards() (KeyboardList, error) {
	reply, err := control(ControlSocketPath, controlRequest{Command: "list"})
	return reply.KeyboardList, err
}

// SelectKeyboard makes the daemon use a keyboard. An empty id means automatic.
func SelectKeyboard(id string) (KeyboardList, error) {
	reply, err := control(ControlSocketPath, controlRequest{Command: "select", ID: id})
	return reply.KeyboardList, err
}

// AppliedConfig returns the config the running daemon uses.
func AppliedConfig() (string, error) {
	reply, err := control(ControlSocketPath, controlRequest{Command: "config"})
	return reply.Config, err
}

// ApplyConfig checks a config and puts it into effect.
func ApplyConfig(text string) error {
	_, err := control(ControlSocketPath, controlRequest{Command: "configure", Config: text})
	return err
}

// Speed returns the pointer speed, as a percentage of NormalSpeed.
func Speed() (int, error) {
	reply, err := control(ControlSocketPath, controlRequest{Command: "speed"})
	return reply.Speed, err
}

// SetSpeed changes the pointer speed now, and for later starts.
func SetSpeed(percent int) error {
	_, err := control(ControlSocketPath, controlRequest{Command: "set-speed", Speed: percent})
	return err
}

func control(path string, req controlRequest) (controlReply, error) {
	conn, err := net.DialTimeout("unix", path, controlTimeout)
	if err != nil {
		return controlReply{}, fmt.Errorf("cannot reach Quill; check it with: quill status (%w)", err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(controlTimeout))

	if err := json.NewEncoder(conn).Encode(req); err != nil {
		return controlReply{}, err
	}
	var reply controlReply
	if err := json.NewDecoder(conn).Decode(&reply); err != nil {
		return controlReply{}, fmt.Errorf("unexpected answer from Quill: %w", err)
	}
	if reply.Error == unknownCommand {
		return controlReply{}, fmt.Errorf("the Quill service is an older version; update it with: sudo %s upgrade", os.Args[0])
	}
	if reply.Error != "" {
		return controlReply{}, errors.New(reply.Error)
	}
	return reply, nil
}
