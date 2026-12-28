package main

import (
	"fmt"
	"io"
	"os"
	"strings"
)

// logo is assets/logo/quill.svg drawn with half blocks, 20x20 pixels.
const logo = `
  ▄██████████████▄
▄█▀              ▀█▄
██    ██▄         ██
██    ████▄▄      ██
██    ██  ███▄    ██
██    ██▄██████   ██
██    ███▀▀       ██
██    ██          ██
▀█▄              ▄█▀
  ▀██████████████▀
`

const logoWidth = 20

// printLogo shows the logo to people and leaves piped output clean for scripts.
func printLogo(out io.Writer) {
	if isTerminal(out) {
		fmt.Fprint(out, renderLogo())
	}
}

func isTerminal(out io.Writer) bool {
	f, ok := out.(*os.File)
	if !ok || os.Getenv("TERM") == "dumb" {
		return false
	}
	info, err := f.Stat()
	return err == nil && info.Mode()&os.ModeCharDevice != 0
}

// renderLogo puts the name beside the logo.
func renderLogo() string {
	rows := strings.Split(strings.Trim(logo, "\n"), "\n")
	beside := map[int]string{
		len(rows)/2 - 1: "Quill",
		len(rows) / 2:   "Mouse control from your home row",
	}

	var b strings.Builder
	b.WriteByte('\n')
	for i, row := range rows {
		line := fmt.Sprintf("  %-*s   %s", logoWidth, row, beside[i])
		b.WriteString(strings.TrimRight(line, " ") + "\n")
	}
	b.WriteByte('\n')
	return b.String()
}
