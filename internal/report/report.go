// Package report describes Quill's recent crashes for a public bug report.
//
// Quill handles every keystroke, and a Go crash trace shows the values its
// functions were called with, which may include a key. Logs also hold device
// names and paths. So nothing is copied from the log unless it matches one of
// the patterns below; anything unknown is left out.
package report

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"runtime"
	"runtime/debug"
	"strings"

	"github.com/smalik2811/quill/internal/version"
)

// IssuesURL is where a report can be posted.
const IssuesURL = "https://github.com/smalik2811/quill/issues/new/choose"

const (
	unit       = "quill.service"
	maxCrashes = 5
	maxFrames  = 25
	leftOut    = "(details left out, as they may be private)"
)

// ErrNoAccess means the user may not read the service's log.
var ErrNoAccess = errors.New("cannot read the service's log")

// Generate reads the service's log and returns the report.
func Generate() (string, error) {
	out, err := exec.Command("journalctl", "-u", unit, "--since=-7d", "-n", "5000", "-o", "cat", "-q", "--no-pager").Output()
	if err != nil {
		return "", fmt.Errorf("%w: %w", ErrNoAccess, err)
	}
	if len(out) == 0 && os.Geteuid() != 0 {
		return "", ErrNoAccess
	}
	return render(systemFacts(), parse(string(out))), nil
}

type crash struct {
	reason string
	frames []string
	count  int
}

func (c crash) key() string { return c.reason + "\n" + strings.Join(c.frames, "\n") }

func render(facts []string, crashes []crash) string {
	var b strings.Builder
	b.WriteString("Quill crash report\n\n")
	for _, f := range facts {
		b.WriteString(f + "\n")
	}
	if len(crashes) == 0 {
		b.WriteString("\nNo crashes in the last 7 days.\n")
	}
	for _, c := range crashes {
		fmt.Fprintf(&b, "\nFailure, seen %d time(s) in the last 7 days:\n  %s\n", c.count, c.reason)
		for _, f := range c.frames {
			fmt.Fprintf(&b, "    %s\n", f)
		}
	}
	return b.String()
}

var (
	goroutineLine = regexp.MustCompile(`^goroutine \d+ .*\[.*\]:$`)
	signalLine    = regexp.MustCompile(`^\[signal (SIG[A-Z]+)`)
	// The arguments, in the last parentheses, are matched but never kept.
	frameLine = regexp.MustCompile(`^(?:created by )?([\w./@%-]+(?:\(\*?\w+\))?[\w.\-]*(?:\[\.\.\.\])?)(?:\([^()]*\)| in goroutine \d+)$`)
	fileLine  = regexp.MustCompile(`^\s+\S.*?([\w.@-]+/[\w.-]+\.go:\d+)(?: \+0x[0-9a-f]+)?$`)
	resultRe  = regexp.MustCompile(`^quill\.service: Failed with result '([a-z-]+)'\.$`)

	numberRe    = regexp.MustCompile(`0x[0-9a-fA-F]+|\d+`)
	plainTextRe = regexp.MustCompile(`^[A-Za-z ,.:;()\[\]/-]+$`)
)

// parse finds the distinct crashes in a log, most recent first.
func parse(log string) []crash {
	var found []crash
	var current *crash
	goroutines := 0
	stopping := false

	finish := func() {
		if current != nil {
			found = append(found, *current)
			current = nil
		}
	}
	begin := func(reason string) {
		finish()
		current = &crash{reason: reason}
		goroutines = 0
	}

	for line := range strings.Lines(log) {
		line = strings.TrimRight(line, "\r\n")
		if m := resultRe.FindStringSubmatch(line); m != nil {
			// systemd's verdict follows the program's own output, if there was any.
			if current == nil {
				if stopping {
					begin("failed while stopping: " + m[1])
				} else {
					begin("failed without an error message: " + m[1])
				}
			}
			finish()
			stopping = false
			continue
		}
		if strings.HasSuffix(line, "Received termination signal, shutting down gracefully...") {
			stopping = true
			continue
		}
		if strings.HasPrefix(line, "Started ") {
			stopping = false
			continue
		}
		if text, ok := strings.CutPrefix(line, "panic: "); ok {
			begin("panic: " + runtimeText(text, "runtime error: "))
			continue
		}
		if text, ok := strings.CutPrefix(line, "fatal error: "); ok {
			begin("fatal error: " + runtimeText(text, ""))
			continue
		}
		if text, ok := strings.CutPrefix(line, "Error: quill exited with error"); ok {
			begin("error: " + knownError(text))
			continue
		}
		if current == nil {
			continue
		}
		if m := signalLine.FindStringSubmatch(line); m != nil {
			current.reason += " (" + m[1] + ")"
			continue
		}
		if goroutineLine.MatchString(line) {
			goroutines++
			continue
		}
		// Only the goroutine that crashed matters.
		if goroutines != 1 || len(current.frames) >= maxFrames {
			continue
		}
		if m := fileLine.FindStringSubmatch(line); m != nil {
			if n := len(current.frames); n > 0 && !strings.Contains(current.frames[n-1], "  ") {
				current.frames[n-1] += "  " + m[1]
			}
		} else if m := frameLine.FindStringSubmatch(line); m != nil {
			current.frames = append(current.frames, m[1])
		}
	}
	finish()
	return distinct(found)
}

func distinct(found []crash) []crash {
	var result []crash
	index := map[string]int{}
	for i := len(found) - 1; i >= 0; i-- {
		c := found[i]
		if at, ok := index[c.key()]; ok {
			result[at].count++
			continue
		}
		if len(result) == maxCrashes {
			continue
		}
		c.count = 1
		index[c.key()] = len(result)
		result = append(result, c)
	}
	return result
}

// runtimeText keeps messages written by Go itself, without the numbers in
// them. Other text comes from a program's data.
func runtimeText(text, prefix string) string {
	text, _, _ = strings.Cut(text, " [recovered")
	if !strings.HasPrefix(text, prefix) {
		return leftOut
	}
	text = numberRe.ReplaceAllString(text, "N")
	if !plainTextRe.MatchString(text) {
		return prefix + leftOut
	}
	return text
}

// knownErrors are fixed parts of Quill's and Linux's error messages. The rest
// of such a message may hold a device name or a path.
var knownErrors = []string{
	"another copy of Quill is already running",
	"failed to read your keyboard",
	"failed to list input devices",
	"no usable keyboard",
	"failed to open",
	"failed to create quill keyboard",
	"failed to create quill pointer",
	"another program has already grabbed your keyboard",
	"failed to grab your keyboard",
	"failed to set your keyboard to non block",
	"permission denied",
	"operation not permitted",
	"no such file or directory",
	"no such device",
	"device or resource busy",
	"input/output error",
	"invalid argument",
	"too many open files",
}

func knownError(text string) string {
	var parts []string
	for _, known := range knownErrors {
		if strings.Contains(text, known) {
			parts = append(parts, known)
		}
	}
	if len(parts) == 0 {
		return leftOut
	}
	return strings.Join(parts, ": ")
}

func systemFacts() []string {
	quill := "unknown"
	if info, ok := debug.ReadBuildInfo(); ok {
		quill = version.Current
		for _, s := range info.Settings {
			if s.Key == "vcs.revision" {
				quill += " " + s.Value
			}
		}
	}
	distro := "unknown"
	if data, err := os.ReadFile("/etc/os-release"); err == nil {
		for line := range strings.Lines(string(data)) {
			if name, ok := strings.CutPrefix(strings.TrimSpace(line), "PRETTY_NAME="); ok {
				distro = strings.Trim(name, `"'`)
			}
		}
	}
	kernel, _ := os.ReadFile("/proc/sys/kernel/osrelease")
	return []string{
		"Quill:   " + quill,
		"Go:      " + runtime.Version() + " " + runtime.GOARCH,
		"System:  " + distro,
		"Kernel:  " + strings.TrimSpace(string(kernel)),
	}
}
