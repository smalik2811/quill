package report

import (
	"os"
	"os/exec"
	"strings"
	"testing"
)

const crashEnv = "QUILL_REPORT_TEST_CRASH"

type device struct{ held []string }

//go:noinline
func (d *device) press(code uint16, secret string) string {
	return d.held[code] + secret
}

// TestCrashHelper crashes for real when run by the tests below.
func TestCrashHelper(t *testing.T) {
	switch os.Getenv(crashEnv) {
	case "index":
		(&device{}).press(48879, "hunter2")
	case "nil":
		var d *device
		d.press(48879, "hunter2")
	case "custom":
		panic("pressed key hunter2")
	case "map":
		go func() { panic("unrelated") }()
		select {}
	}
}

func realCrash(t *testing.T, kind string) string {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^TestCrashHelper$")
	cmd.Env = append(os.Environ(), crashEnv+"="+kind)
	out, err := cmd.CombinedOutput()
	if err == nil {
		t.Fatal("the helper did not crash")
	}
	return string(out)
}

func TestParse_RealCrashesLeaveOutValues(t *testing.T) {
	for kind, want := range map[string]string{
		"index":  "panic: runtime error: index out of range [N] with length N",
		"nil":    "panic: runtime error: invalid memory address or nil pointer dereference (SIGSEGV)",
		"custom": "panic: " + leftOut,
	} {
		raw := realCrash(t, kind)
		text := render(nil, parse(raw))
		if !strings.Contains(text, want+"\n") {
			t.Errorf("%s: want %q in:\n%s\nraw:\n%s", kind, want, text, raw)
		}
		for _, secret := range []string{"0x", "hunter2", "48879", "beef", "/home/", "/tmp/"} {
			if strings.Contains(text, secret) {
				t.Errorf("%s: report contains %q:\n%s", kind, secret, text)
			}
		}
		if kind != "custom" && !strings.Contains(text, "report.(*device).press  report/report_test.go:") {
			t.Errorf("%s: report does not show where it crashed:\n%s", kind, text)
		}
	}
}

func TestParse_ServiceLog(t *testing.T) {
	log := `2026/12/28 17:08:39 using keyboard: Robin's Secret Keyboard
Error: quill exited with error: failed to read your keyboard, got: failed to open Robin's Secret Keyboard at /dev/input/event3, got: open /dev/input/event3: permission denied
quill.service: Main process exited, code=exited, status=1/FAILURE
quill.service: Failed with result 'exit-code'.
Error: quill exited with error: failed to read your keyboard, got: failed to open Other at /dev/input/event9, got: permission denied
quill.service: Failed with result 'exit-code'.
Error: quill exited with error: something about Robin
quill.service: Failed with result 'exit-code'.
quill.service: A process of this unit has been killed by the OOM killer.
quill.service: Failed with result 'oom-kill'.
2026/12/28 16:38:48 Received termination signal, shutting down gracefully...
quill.service: Failed with result 'exit-code'.
panic: Robin
junk(from Robin)
`
	text := render(nil, parse(log))
	for _, want := range []string{
		"seen 2 time(s) in the last 7 days:\n  error: failed to read your keyboard: failed to open: permission denied\n",
		"error: " + leftOut,
		"failed without an error message: oom-kill",
		"failed while stopping: exit-code",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("missing %q in:\n%s", want, text)
		}
	}
	for _, secret := range []string{"Robin", "event3", "Other"} {
		if strings.Contains(text, secret) {
			t.Errorf("report contains %q:\n%s", secret, text)
		}
	}
	if text := render(nil, parse("quill shut down gracefully.\n")); !strings.Contains(text, "No crashes") {
		t.Errorf("got:\n%s", text)
	}
}
