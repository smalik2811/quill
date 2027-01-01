package main

import (
	"io"
	"strings"
	"testing"
)

func TestAskUseDefaults(t *testing.T) {
	for input, want := range map[string]bool{
		"d\n": true, "Default\n": true, "what\nd\n": true,
		"a\n": false, "\na\n": false, "": false, "yes\n": false,
	} {
		if got := askUseDefaults(strings.NewReader(input), io.Discard); got != want {
			t.Errorf("answer %q = %v, want %v", input, got, want)
		}
	}
}
