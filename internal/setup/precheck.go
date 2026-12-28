package setup

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/user"

	"github.com/smalik2811/quill/internal/quill"
)

// NothingToDo explains that a command's goal is already reached. It is an error
// only so that the command stops; it is not a failure.
type NothingToDo string

func (n NothingToDo) Error() string { return string(n) }

// CheckStart, CheckStop, CheckInstall and CheckUninstall return nil if the
// command makes sense now. They need no root, so people are not asked for a
// password in vain.
func CheckStart() error { return gatherState().checkStart() }

func CheckStop() error { return gatherState().checkStop() }

func CheckInstall(self, source string) error {
	files, err := compareInstalled(source)
	if err != nil {
		return err
	}
	return gatherState().checkInstall(self, files)
}

func CheckUninstall(self string, purge bool) error {
	_, userErr := user.Lookup(serviceUser)
	_, dirErr := os.Stat(stateDir)
	return gatherState().checkUninstall(self, purge, userErr == nil || dirErr == nil)
}

// CheckNoOtherCopy finds a copy running outside the service. The service would
// fail to start beside it. It needs root to see one.
func CheckNoOtherCopy() error {
	if ServiceActive() {
		return nil
	}
	if err := quill.CheckNotRunning(); errors.Is(err, quill.ErrAlreadyRunning) {
		return fmt.Errorf("%w outside the service, probably from `quill run`; stop that one first with Ctrl+C", err)
	} else if err != nil {
		return err
	}
	return nil
}

func (s state) checkStart() error {
	switch {
	case !s.installed():
		return errNotInstalled
	case s.service == "active":
		return NothingToDo("Quill is already running.")
	}
	return nil
}

func (s state) checkStop() error {
	switch {
	case !s.installed():
		return errNotInstalled
	case s.service == "inactive":
		return NothingToDo("Quill is already stopped.")
	case s.service == "failed":
		return NothingToDo("Quill is already stopped, because it kept crashing. See: quill status")
	}
	return nil
}

type installedFiles int

const (
	filesSame          installedFiles = iota
	filesOtherBinary                  // a different build of Quill
	filesOtherSettings                // same program, but its system files were changed
)

func compareInstalled(source string) (installedFiles, error) {
	same := func(path string, want []byte) bool {
		got, err := os.ReadFile(path)
		return err == nil && bytes.Equal(got, want)
	}
	binary, err := os.ReadFile(source)
	if err != nil {
		return 0, err
	}
	if !same(binaryPath, binary) {
		return filesOtherBinary, nil
	}
	for _, f := range configFiles {
		if !same(f.path, f.content) {
			return filesOtherSettings, nil
		}
	}
	return filesSame, nil
}

// checkInstall lets a damaged installation through, since installing repairs it.
func (s state) checkInstall(self string, files installedFiles) error {
	if !s.complete() || files == filesOtherSettings {
		return nil
	}
	if files == filesOtherBinary {
		return fmt.Errorf("a different build of Quill is already installed; to replace it, run: sudo %s upgrade", self)
	}
	if s.service == "active" {
		return NothingToDo("Quill is already installed and running.")
	}
	return NothingToDo("Quill is already installed, but not running. Start it with: sudo " + self + " start")
}

func (s state) checkUninstall(self string, purge, leftovers bool) error {
	switch {
	case s.installed(), purge && leftovers:
		return nil
	case leftovers:
		return NothingToDo("Quill is not installed. To also delete its user and saved settings, run: sudo " + self + " uninstall --purge")
	}
	return NothingToDo("Quill is not installed.")
}
