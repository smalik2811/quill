package setup

import (
	"errors"
	"testing"
)

func TestPrechecks(t *testing.T) {
	installed := func(service string) state {
		return state{binary: true, userExists: true, userHasInput: true, service: service}
	}
	absent := state{missingFiles: len(configFiles), service: "inactive"}
	damaged := installed("active")
	damaged.missingFiles = 1

	const (
		goAhead = iota
		nothingToDo
		refuse
	)
	for name, tt := range map[string]struct {
		err  error
		want int
	}{
		"start stopped":                  {installed("inactive").checkStart(), goAhead},
		"start after crashes":            {installed("failed").checkStart(), goAhead},
		"start running":                  {installed("active").checkStart(), nothingToDo},
		"start not installed":            {absent.checkStart(), refuse},
		"stop running":                   {installed("active").checkStop(), goAhead},
		"stop while retrying":            {installed("activating").checkStop(), goAhead},
		"stop stopped":                   {installed("inactive").checkStop(), nothingToDo},
		"stop crashed":                   {installed("failed").checkStop(), nothingToDo},
		"stop not installed":             {absent.checkStop(), refuse},
		"install new":                    {absent.checkInstall("quill", filesOtherBinary), goAhead},
		"install repairs":                {damaged.checkInstall("quill", filesOtherBinary), goAhead},
		"install restores changed files": {installed("active").checkInstall("quill", filesOtherSettings), goAhead},
		"install again":                  {installed("active").checkInstall("quill", filesSame), nothingToDo},
		"install again, stopped":         {installed("inactive").checkInstall("quill", filesSame), nothingToDo},
		"install over another build":     {installed("active").checkInstall("quill", filesOtherBinary), refuse},
		"uninstall":                      {installed("active").checkUninstall("quill", false, true), goAhead},
		"uninstall damaged":              {damaged.checkUninstall("quill", false, true), goAhead},
		"uninstall not installed":        {absent.checkUninstall("quill", false, false), nothingToDo},
		"uninstall, leftovers":           {absent.checkUninstall("quill", false, true), nothingToDo},
		"purge leftovers":                {absent.checkUninstall("quill", true, true), goAhead},
		"purge, nothing left":            {absent.checkUninstall("quill", true, false), nothingToDo},
	} {
		got := goAhead
		if tt.err != nil {
			got = refuse
			if _, ok := errors.AsType[NothingToDo](tt.err); ok {
				got = nothingToDo
			}
		}
		if got != tt.want {
			t.Errorf("%s: %v", name, tt.err)
		}
	}
}
