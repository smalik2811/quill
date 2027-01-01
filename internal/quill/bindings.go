package quill

import (
	_ "embed"
	"errors"
	"fmt"
	"log"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/BurntSushi/toml"
	"github.com/holoplot/go-evdev"
)

// DefaultConfig is the commented file that `quill config init` writes. It is
// also where the default bindings come from.
//
//go:embed default.toml
var DefaultConfig string

// bindings holds the user's settings: mainly what each physical key does.
type bindings struct {
	toggle map[evdev.EvCode]bool
	// pointer maps a key to the default key of its action. The rest of Quill
	// only knows the default keys.
	pointer map[evdev.EvCode]evdev.EvCode
	// timeout is how long pointer mode lasts without a key press; 0 is forever.
	timeout time.Duration
	// hidePointer hides the mouse pointer in keyboard mode; see cue.go.
	hidePointer bool
}

const (
	toggleAction       = "toggle"
	timeoutSetting     = "timeout"
	hidePointerSetting = "hide_pointer"
	maxTimeout         = time.Hour
)

// actions lists every configurable action in file order, with the key that
// stands for it internally.
var actions = []struct {
	name string
	code evdev.EvCode
}{
	{toggleAction, evdev.KEY_CAPSLOCK},
	{"move.left", evdev.KEY_H},
	{"move.down", evdev.KEY_J},
	{"move.up", evdev.KEY_K},
	{"move.right", evdev.KEY_L},
	{"hold.precise", evdev.KEY_A},
	{"hold.scroll", evdev.KEY_S},
	{"hold.zoom", evdev.KEY_Z},
	{"click.left", evdev.KEY_N},
	{"click.right", evdev.KEY_M},
	{"click.middle", evdev.KEY_SPACE},
	{"click.back", evdev.KEY_Q},
	{"click.forward", evdev.KEY_W},
}

var defaultBindings = func() *bindings {
	b, err := parseBindings(DefaultConfig)
	if err != nil {
		panic("default.toml: " + err.Error())
	}
	return b
}()

// CheckConfig reports everything wrong with a config file's contents.
func CheckConfig(text string) error {
	_, err := parseBindings(text)
	return err
}

func parseBindings(text string) (*bindings, error) {
	defaults, err := decodeConfig(DefaultConfig)
	if err != nil {
		return nil, err
	}
	custom, err := decodeConfig(text)
	if err != nil {
		return nil, err
	}

	b := &bindings{toggle: map[evdev.EvCode]bool{}, pointer: map[evdev.EvCode]evdev.EvCode{}}
	b.timeout = *defaults.timeout
	if custom.timeout != nil {
		b.timeout = *custom.timeout
	}
	b.hidePointer = *defaults.hidePointer
	if custom.hidePointer != nil {
		b.hidePointer = *custom.hidePointer
	}
	usedBy := map[evdev.EvCode]string{}
	var errs []error
	for _, action := range actions {
		label := action.name
		keys, ok := custom.keys[action.name]
		if !ok {
			keys = defaults.keys[action.name]
			label += " (its default, since the file does not set it)"
		}
		if action.name == toggleAction && len(keys) == 0 {
			errs = append(errs, errors.New("toggle: needs a key, or you could not enter pointer mode"))
		}
		for _, name := range keys {
			code, err := parseKey(name)
			if err == nil {
				err = checkKeyFor(action.name, code)
			}
			if err != nil {
				errs = append(errs, fmt.Errorf("%s: %w", action.name, err))
				continue
			}
			if other, taken := usedBy[code]; taken {
				errs = append(errs, fmt.Errorf("%q is used twice: for %s and for %s", keyName(code), other, label))
				continue
			}
			usedBy[code] = label
			if action.name == toggleAction {
				b.toggle[code] = true
			} else {
				b.pointer[code] = action.code
			}
		}
	}
	if err := errors.Join(errs...); err != nil {
		return nil, err
	}
	return b, nil
}

// config is what a file sets, before the defaults are filled in.
type config struct {
	keys        map[string][]string // by action
	timeout     *time.Duration
	hidePointer *bool
}

func decodeConfig(text string) (*config, error) {
	var raw map[string]any
	if _, err := toml.Decode(text, &raw); err != nil {
		var parseErr toml.ParseError
		if errors.As(err, &parseErr) {
			return nil, fmt.Errorf("line %d: %s", parseErr.Position.Line, parseErr.Message)
		}
		return nil, err
	}

	flat := map[string]any{}
	for name, value := range raw {
		if section, ok := value.(map[string]any); ok {
			for key, v := range section {
				flat[name+"."+key] = v
			}
			continue
		}
		flat[name] = value
	}

	result := &config{keys: map[string][]string{}}
	var errs []error
	for name, value := range flat {
		if name == timeoutSetting {
			timeout, err := parseTimeout(value)
			if err != nil {
				errs = append(errs, fmt.Errorf("%s: %w", name, err))
				continue
			}
			result.timeout = &timeout
			continue
		}
		if name == hidePointerSetting {
			hide, ok := value.(bool)
			if !ok {
				errs = append(errs, fmt.Errorf("%s: must be true or false", name))
				continue
			}
			result.hidePointer = &hide
			continue
		}
		if !slices.ContainsFunc(actions, func(a struct {
			name string
			code evdev.EvCode
		}) bool {
			return a.name == name
		}) {
			_, last, _ := strings.Cut(name, ".")
			if last == timeoutSetting || last == toggleAction || last == hidePointerSetting {
				errs = append(errs, fmt.Errorf("%s: put %s above the first [section]", name, last))
				continue
			}
			errs = append(errs, fmt.Errorf("%s: there is no such setting", name))
			continue
		}
		keys, err := keyNames(value)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", name, err))
			continue
		}
		result.keys[name] = keys
	}
	slices.SortFunc(errs, func(a, b error) int { return strings.Compare(a.Error(), b.Error()) })
	return result, errors.Join(errs...)
}

func parseTimeout(value any) (time.Duration, error) {
	seconds, ok := value.(int64)
	if !ok || seconds < 0 || seconds > int64(maxTimeout/time.Second) {
		return 0, fmt.Errorf("must be a whole number of seconds up to %d, or 0 for never", maxTimeout/time.Second)
	}
	return time.Duration(seconds) * time.Second, nil
}

// keyNames accepts "h" as well as ["h", "left"].
func keyNames(value any) ([]string, error) {
	badType := errors.New(`must be a list of keys, such as ["h"]`)
	switch v := value.(type) {
	case string:
		return []string{v}, nil
	case []any:
		names := []string{}
		for _, item := range v {
			name, ok := item.(string)
			if !ok {
				return nil, badType
			}
			names = append(names, name)
		}
		return names, nil
	default:
		return nil, badType
	}
}

var keyAliases = map[string]string{
	";": "semicolon", ",": "comma", ".": "dot", "/": "slash", "'": "apostrophe",
	"[": "leftbrace", "]": "rightbrace", "\\": "backslash", "`": "grave", "-": "minus", "=": "equal",
	"escape": "esc", "return": "enter", "caps": "capslock",
}

func parseKey(name string) (evdev.EvCode, error) {
	n := strings.ToLower(strings.TrimSpace(name))
	if alias, ok := keyAliases[n]; ok {
		n = alias
	}
	code, ok := evdev.KEYFromString["KEY_"+strings.ToUpper(strings.TrimPrefix(n, "key_"))]
	if !ok || code == evdev.KEY_RESERVED {
		return 0, fmt.Errorf("unknown key %q; list the names with: quill config keys", name)
	}
	return code, nil
}

func keyName(code evdev.EvCode) string {
	return strings.ToLower(strings.TrimPrefix(evdev.KEYToString[code], "KEY_"))
}

// checkKeyFor rejects bindings that would make the keyboard hard to use.
func checkKeyFor(action string, code evdev.EvCode) error {
	if action != toggleAction {
		if isModifierKey(code) {
			return fmt.Errorf("%q cannot be used, because shortcuts need it", keyName(code))
		}
		return nil
	}
	digit := code >= evdev.KEY_1 && code <= evdev.KEY_0
	switch {
	case isLetterKey(code), digit, slices.Contains([]evdev.EvCode{
		evdev.KEY_SPACE, evdev.KEY_ENTER, evdev.KEY_BACKSPACE, evdev.KEY_TAB, evdev.KEY_ESC,
		evdev.KEY_LEFTSHIFT, evdev.KEY_LEFTCTRL, evdev.KEY_LEFTALT, evdev.KEY_LEFTMETA,
	}, code):
		return fmt.Errorf("%q cannot be used, because it would stop working for everything else", keyName(code))
	}
	return nil
}

// KeyNames lists the names of the keys found on ordinary keyboards.
func KeyNames() []string {
	var names []string
	for code := evdev.EvCode(evdev.KEY_ESC); code <= evdev.KEY_COMPOSE; code++ {
		if evdev.KEYToString[code] != "" {
			names = append(names, keyName(code))
		}
	}
	for code := evdev.EvCode(evdev.KEY_F13); code <= evdev.KEY_F24; code++ {
		names = append(names, keyName(code))
	}
	return names
}

// bindingStore holds the applied config. The daemon keeps its own copy because
// it has no access to home directories.
type bindingStore struct {
	file    string
	current atomic.Pointer[bindings]

	mu   sync.Mutex
	text string
}

func newBindingStore(file string) *bindingStore {
	s := &bindingStore{file: file, text: DefaultConfig}
	s.current.Store(defaultBindings)

	data, err := os.ReadFile(file)
	if errors.Is(err, os.ErrNotExist) {
		return s
	}
	if err == nil {
		var b *bindings
		if b, err = parseBindings(string(data)); err == nil {
			s.text = string(data)
			s.current.Store(b)
			return s
		}
	}
	log.Printf("using the default keybindings, because %s cannot be used: %v", file, err)
	return s
}

func (s *bindingStore) config() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.text
}

// apply saves a config and puts it into effect with the next key press.
func (s *bindingStore) apply(text string) error {
	b, err := parseBindings(text)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := saveFile(s.file, text); err != nil {
		return fmt.Errorf("cannot save the config: %w", err)
	}
	s.text = text
	s.current.Store(b)
	return nil
}
