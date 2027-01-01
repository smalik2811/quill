package main

import (
	"strings"
	"testing"

	"github.com/smalik2811/quill/internal/quill"
)

func TestKeyboardCommand(t *testing.T) {
	list := quill.KeyboardList{Keyboards: []quill.Keyboard{
		{ID: "a-1", Name: "Laptop", Connection: "built-in", Active: true},
		{ID: "b-2", Name: "Keychron", Connection: "bluetooth", Selected: true},
	}}
	for arg, want := range map[string]string{"2": "b-2", "a-1": "a-1", "auto": ""} {
		if id, _, err := resolveKeyboard(list, arg); err != nil || id != want {
			t.Errorf("resolveKeyboard(%q) = %q, %v; want %q", arg, id, err, want)
		}
	}
	for _, arg := range []string{"0", "3", "", "Laptop"} {
		if _, _, err := resolveKeyboard(list, arg); err == nil {
			t.Errorf("resolveKeyboard(%q) should fail", arg)
		}
	}
	var out strings.Builder
	if err := printKeyboards(&out, list); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"1   Laptop", "in use", "chosen, but not in use"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("missing %q in:\n%s", want, out.String())
		}
	}
}
