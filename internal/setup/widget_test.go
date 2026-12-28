package setup

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/user"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const putCommand = "omarchy bar put status.quill --section centerEnd --index 0"

func newTestWidget(t *testing.T) (*Widget, *[]string) {
	t.Helper()
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "omarchy"), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)
	var calls []string
	return &Widget{Out: io.Discard, home: t.TempDir(), run: func(name string, args ...string) error {
		calls = append(calls, name+" "+strings.Join(args, " "))
		return nil
	}}, &calls
}

func TestWidget_InstallUpgradeRemove(t *testing.T) {
	w, calls := newTestWidget(t)
	stale := filepath.Join(w.dir(), "code-000000000000")

	if err := w.Install(true); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(*calls, putCommand) {
		t.Errorf("a new widget was not put on the bar: %q", *calls)
	}

	// An upgrade refreshes the files but respects the user's bar.
	if err := os.Mkdir(stale, 0o755); err != nil {
		t.Fatal(err)
	}
	*calls = nil
	if err := w.Install(true); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(stale); err == nil {
		t.Error("upgrade left the previous version's code behind")
	}
	var manifest struct{ EntryPoints map[string]string }
	data, _ := os.ReadFile(filepath.Join(w.dir(), "manifest.json"))
	if err := json.Unmarshal(data, &manifest); err != nil {
		t.Fatal(err)
	}
	entry := manifest.EntryPoints["barWidget"]
	if _, err := os.Stat(filepath.Join(w.dir(), entry)); err != nil || !strings.HasPrefix(entry, codeDirPrefix) {
		t.Errorf("manifest entry point %q: %v", entry, err)
	}
	if slices.Contains(*calls, putCommand) {
		t.Error("upgrade put the widget back on the bar")
	}

	// Asking for it explicitly does put it back.
	if err := w.Install(false); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(*calls, putCommand) {
		t.Error("explicit install did not put the widget on the bar")
	}

	for range 2 { // the second run finds nothing to do
		if err := w.Remove(); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := os.Stat(w.dir()); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("widget directory still exists: %v", err)
	}
}

func TestWidget_RemoveKeepsUserFiles(t *testing.T) {
	w, _ := newTestWidget(t)
	if err := w.Install(true); err != nil {
		t.Fatal(err)
	}
	mine := filepath.Join(w.dir(), "notes.txt")
	if err := os.WriteFile(mine, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := w.Remove(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(mine); err != nil {
		t.Errorf("user's file was deleted: %v", err)
	}
}

func TestWidget_LeftoverDirectoryCountsAsNew(t *testing.T) {
	w, calls := newTestWidget(t)
	if err := os.MkdirAll(filepath.Join(w.dir(), "code-000000000000"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := w.Install(true); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(*calls, putCommand) {
		t.Errorf("widget was not put on the bar: %q", *calls)
	}
}

func TestWidget_FailedInstallCanBeRetriedAsNew(t *testing.T) {
	w, _ := newTestWidget(t)
	boom := errors.New("bar is not running")
	w.run = func(string, ...string) error { return boom }
	if err := w.Install(true); !errors.Is(err, boom) {
		t.Errorf("err = %v, want %v", err, boom)
	}
	if _, err := os.Stat(w.dir()); !errors.Is(err, os.ErrNotExist) {
		t.Error("failed install left files behind")
	}
}

func TestWidget_LeavesLinksAndOtherDesktopsAlone(t *testing.T) {
	w, calls := newTestWidget(t)
	target := t.TempDir()
	if err := os.MkdirAll(filepath.Dir(w.dir()), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, w.dir()); err != nil {
		t.Fatal(err)
	}
	if err := w.Install(true); err != nil {
		t.Fatal(err)
	}
	if entries, _ := os.ReadDir(target); len(entries) > 0 || len(*calls) > 0 {
		t.Error("install wrote through a link")
	}

	t.Setenv("PATH", t.TempDir())
	w.home = t.TempDir()
	if err := w.Install(true); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(w.dir()); err == nil {
		t.Error("installed a widget without Omarchy")
	}
}

func TestInstaller_WidgetRunsAsEachDesktopUser(t *testing.T) {
	me, err := user.Current()
	if err != nil {
		t.Fatal(err)
	}
	if !isHuman(me) {
		t.Skip("needs a regular user account")
	}
	for _, withWidget := range []bool{true, false} {
		i, _ := newTestInstaller(t)
		i.Widget = withWidget
		var got []string
		i.runAs = func(u *user.User, args ...string) (string, error) {
			got = append(got, u.Username+": "+strings.Join(args, " "))
			return "", errors.New("a widget problem must not fail the install")
		}
		if err := os.MkdirAll(i.path("/run/user/"+me.Uid+"/hypr"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := i.Install(writeSource(t, "v1")); err != nil {
			t.Fatal(err)
		}
		var want []string
		if withWidget {
			want = []string{me.Username + ": /usr/local/bin/quill widget install --only-if-new"}
		}
		if !slices.Equal(got, want) {
			t.Errorf("widget=%v: ran %q, want %q", withWidget, got, want)
		}
	}
}
