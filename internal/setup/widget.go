package setup

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/smalik2811/quill/integrations/omarchy"
)

// Widget manages the Omarchy bar widget of the calling user.
type Widget struct {
	Out  io.Writer
	home string
	run  func(name string, args ...string) error
	// retryDelay is the pause between attempts while the bar discovers the plugin.
	retryDelay time.Duration
}

func NewWidget(out io.Writer) (*Widget, error) {
	if os.Geteuid() == 0 {
		return nil, errors.New("the widget belongs to your desktop user; run this without sudo")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	return &Widget{Out: out, home: home, run: runCommand, retryDelay: time.Second}, nil
}

func (w *Widget) dir() string {
	return filepath.Join(w.home, ".config/omarchy/plugins", omarchy.WidgetID)
}

func (w *Widget) say(format string, args ...any) { fmt.Fprintf(w.Out, format+"\n", args...) }

// Install writes the widget and puts it on the bar. With onlyIfNew, a widget
// that was already installed is updated but not put back on the bar, in case
// the user took it off.
func (w *Widget) Install(onlyIfNew bool) error {
	if _, err := exec.LookPath("omarchy"); err != nil {
		w.say("Omarchy not found; skipping the bar widget.")
		return nil
	}

	existed := false
	if info, err := os.Lstat(w.dir()); err == nil {
		if !info.IsDir() {
			w.say("%s is a link; leaving it alone.", w.dir())
			return nil
		}
		// A directory without a manifest is a leftover, not an installed widget.
		_, err := os.Stat(filepath.Join(w.dir(), "manifest.json"))
		existed = err == nil
	}

	if err := w.writeFiles(); err != nil {
		return err
	}
	if existed {
		if err := w.run("omarchy-shell", "shell", "reloadPlugins"); err != nil {
			w.say("The bar will load the update when it next starts: %v", err)
		}
		if onlyIfNew {
			w.say("Updated the bar widget.")
			return nil
		}
	}

	if err := w.putOnBar(); err != nil {
		if !existed {
			// Leave nothing behind, so that the next attempt counts as new.
			err = errors.Join(err, w.removeFiles())
		}
		return err
	}
	w.say("The widget is on the bar. It shows while Quill is running.")
	return nil
}

// Update brings an installed widget up to date, and does nothing for a user
// who does not have it.
func (w *Widget) Update() error {
	if _, err := os.Stat(filepath.Join(w.dir(), "manifest.json")); errors.Is(err, fs.ErrNotExist) {
		w.say("The bar widget is not installed; leaving it that way.")
		return nil
	}
	return w.Install(true)
}

// Remove takes the widget off the bar and deletes its files.
func (w *Widget) Remove() error {
	info, err := os.Lstat(w.dir())
	if errors.Is(err, fs.ErrNotExist) {
		w.say("The bar widget is not installed.")
		return nil
	} else if err != nil {
		return err
	}

	disableErr := w.run("omarchy", "plugin", "disable", omarchy.WidgetID)
	if !info.IsDir() {
		w.say("%s is a link; leaving it in place.", w.dir())
		return disableErr
	}
	if err := errors.Join(disableErr, w.removeFiles()); err != nil {
		return err
	}
	_ = w.run("omarchy-shell", "shell", "rescanPlugins")
	w.say("Removed the bar widget.")
	return nil
}

// putOnBar places the widget just after the clock, unless it is already on the
// bar. It retries because the shell discovers new plugins asynchronously.
func (w *Widget) putOnBar() error {
	var err error
	for attempt := range 5 {
		if attempt > 0 {
			time.Sleep(w.retryDelay)
		}
		if err = w.run("omarchy-shell", "shell", "rescanPlugins"); err != nil {
			continue
		}
		if err = w.run("omarchy", "bar", "put", omarchy.WidgetID, "--section", "centerEnd", "--index", "0"); err == nil {
			return nil
		}
	}
	return err
}

const (
	widgetEntry   = "BarWidget.qml"
	codeDirPrefix = "code-"
)

// widgetFiles returns the files to install, relative to the plugin directory.
// The running bar caches code by path and keeps showing the old version when a
// file changes, so the code goes in a directory named after its contents.
func widgetFiles() (codeDir string, code map[string][]byte, manifest []byte, err error) {
	code = map[string][]byte{}
	hash := sha256.New()
	err = fs.WalkDir(omarchy.Files, omarchy.WidgetID, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		content, err := omarchy.Files.ReadFile(p)
		if err != nil {
			return err
		}
		rel := strings.TrimPrefix(p, omarchy.WidgetID+"/")
		if rel == "manifest.json" {
			manifest = content
			return nil
		}
		fmt.Fprintf(hash, "%s %d\n", rel, len(content))
		hash.Write(content)
		code[rel] = content
		return nil
	})
	if err != nil {
		return "", nil, nil, err
	}

	codeDir = codeDirPrefix + hex.EncodeToString(hash.Sum(nil))[:12]
	entry := []byte(`"barWidget": "` + widgetEntry + `"`)
	if bytes.Count(manifest, entry) != 1 {
		return "", nil, nil, errors.New("widget manifest has no " + widgetEntry + " entry point")
	}
	manifest = bytes.Replace(manifest, entry, []byte(`"barWidget": "`+codeDir+"/"+widgetEntry+`"`), 1)
	return codeDir, code, manifest, nil
}

func (w *Widget) writeFiles() error {
	codeDir, code, manifest, err := widgetFiles()
	if err != nil {
		return err
	}
	for rel, content := range code {
		if err := writeAtomic(filepath.Join(w.dir(), codeDir, rel), bytes.NewReader(content), 0o644); err != nil {
			return err
		}
	}
	// Last, so that it never points at code that is not there yet.
	if err := writeAtomic(filepath.Join(w.dir(), "manifest.json"), bytes.NewReader(manifest), 0o644); err != nil {
		return err
	}
	return w.removeCode(codeDir)
}

// removeCode deletes every installed code directory except keep.
func (w *Widget) removeCode(keep string) error {
	dirs, err := filepath.Glob(filepath.Join(w.dir(), codeDirPrefix+"*"))
	if err != nil {
		return err
	}
	var errs []error
	for _, dir := range dirs {
		if filepath.Base(dir) != keep {
			errs = append(errs, os.RemoveAll(dir))
		}
	}
	return errors.Join(errs...)
}

// removeFiles deletes only what writeFiles created, keeping anything the user added.
func (w *Widget) removeFiles() error {
	err := w.removeCode("")
	if rmErr := os.Remove(filepath.Join(w.dir(), "manifest.json")); !errors.Is(rmErr, fs.ErrNotExist) {
		err = errors.Join(err, rmErr)
	}
	if entries, readErr := os.ReadDir(w.dir()); readErr == nil && len(entries) > 0 {
		w.say("Keeping %s: it holds files Quill did not create.", w.dir())
		return err
	}
	if rmErr := os.Remove(w.dir()); !errors.Is(rmErr, fs.ErrNotExist) {
		err = errors.Join(err, rmErr)
	}
	return err
}
