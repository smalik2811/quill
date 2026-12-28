package main

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestLogo_FitsTerminalAndSkipsPipes(t *testing.T) {
	art := renderLogo()
	for line := range strings.Lines(art) {
		if w := utf8.RuneCountInString(line); w > 80 {
			t.Errorf("line is %d columns wide: %q", w, line)
		}
	}
	for line := range strings.Lines(strings.Trim(logo, "\n")) {
		if w := utf8.RuneCountInString(strings.TrimSpace(line)); w > logoWidth {
			t.Errorf("logo row is %d columns, want at most %d", w, logoWidth)
		}
	}

	var out strings.Builder
	printLogo(&out)
	if out.Len() != 0 {
		t.Error("logo was printed to something that is not a terminal")
	}
}
