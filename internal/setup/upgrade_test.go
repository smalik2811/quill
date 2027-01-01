package setup

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/smalik2811/quill/internal/version"
)

// newUpgrade returns an installed v1 whose service file is outdated, and a v2 binary.
func newUpgrade(t *testing.T) (*Installer, *[]string, string) {
	t.Helper()
	i, calls := newTestInstaller(t)
	if err := i.Install(writeSource(t, "v1")); err != nil {
		t.Fatal(err)
	}
	put(t, i, servicePath, "old unit")
	*calls = nil
	return i, calls, writeSource(t, "v2")
}

func put(t *testing.T, i *Installer, path, content string) {
	t.Helper()
	p := i.path(path)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func expectFile(t *testing.T, i *Installer, path, want string) {
	t.Helper()
	got, err := os.ReadFile(i.path(path))
	if err != nil || string(got) != want {
		t.Errorf("%s = %.20q, %v; want %.20q", path, got, err, want)
	}
}

func mustPlan(t *testing.T, i *Installer, source string) *UpgradePlan {
	t.Helper()
	p, err := i.PlanUpgrade(source)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestPlanUpgrade_ChangesNothing(t *testing.T) {
	i, calls, source := newUpgrade(t)
	p := mustPlan(t, i, source)
	var out strings.Builder
	p.Describe(&out)
	for _, want := range []string{"Replace " + binaryPath, "Replace " + servicePath, "Restart", "stay as they are"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("missing %q in:\n%s", want, out.String())
		}
	}
	if strings.Contains(out.String(), udevPath) {
		t.Errorf("lists an unchanged file:\n%s", out.String())
	}
	if len(*calls) != 0 {
		t.Errorf("planning ran %q", *calls)
	}
	expectFile(t, i, binaryPath, "v1")
	expectFile(t, i, servicePath, "old unit")
}

func TestPlanUpgrade_Versions(t *testing.T) {
	i, _, source := newUpgrade(t)
	i.versionOf = func(string) string { return "999.0.0" }
	if _, err := i.PlanUpgrade(source); err == nil || !strings.Contains(err.Error(), "newer") {
		t.Errorf("err = %v, want a refusal to downgrade", err)
	}
	i.versionOf = func(string) string { return version.Current }
	if mustPlan(t, i, source).UpToDate() {
		t.Error("a different build of the same version should be installable")
	}
	if err := i.Upgrade(mustPlan(t, i, source)); err != nil {
		t.Fatal(err)
	}
	if !mustPlan(t, i, source).UpToDate() {
		t.Error("not up to date after upgrading")
	}

	empty, _ := newTestInstaller(t)
	if _, err := empty.PlanUpgrade(source); err != errNotInstalled {
		t.Errorf("err = %v, want errNotInstalled", err)
	}
}

func TestUpgrade_OnlyDoesWhatChanged(t *testing.T) {
	i, calls, source := newUpgrade(t)
	if err := i.Upgrade(mustPlan(t, i, source)); err != nil {
		t.Fatal(err)
	}
	expectFile(t, i, binaryPath, "v2")
	want := []string{"systemctl daemon-reload", "systemctl reset-failed quill.service", "systemctl restart quill.service"}
	if !slices.Equal(*calls, want) {
		t.Errorf("calls = %q, want %q", *calls, want)
	}
}

func TestUpgrade_KeepsStoppedServiceStopped(t *testing.T) {
	i, calls, source := newUpgrade(t)
	i.unitState = func(...string) string { return "inactive" }
	if err := i.Upgrade(mustPlan(t, i, source)); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(*calls, []string{"systemctl daemon-reload"}) {
		t.Errorf("calls = %q", *calls)
	}
}

func TestUpgrade_PutsPreviousVersionBack(t *testing.T) {
	i, calls, source := newUpgrade(t)
	const config = "[move]\nremoved_setting = [\"x\"]\n"
	put(t, i, appliedConfig, config)
	if err := os.Remove(i.path(modulesPath)); err != nil {
		t.Fatal(err)
	}
	p := mustPlan(t, i, source)
	i.unitState = func(...string) string {
		if got, _ := os.ReadFile(i.path(binaryPath)); string(got) == "v2" {
			return "activating"
		}
		return "active"
	}
	err := i.Upgrade(p)
	if err == nil || !strings.Contains(err.Error(), "previous version is back") {
		t.Fatalf("err = %v", err)
	}
	expectFile(t, i, binaryPath, "v1")
	expectFile(t, i, servicePath, "old unit")
	expectFile(t, i, appliedConfig, config)
	if i.exists(modulesPath) || i.exists(oldConfig) {
		t.Error("files added by the failed upgrade remain")
	}
	if info, _ := os.Stat(i.path(binaryPath)); info.Mode().Perm() != 0o755 {
		t.Errorf("restored binary mode = %v", info.Mode().Perm())
	}
	if last := (*calls)[len(*calls)-1]; last != "systemctl restart quill.service" {
		t.Errorf("last call = %q", last)
	}
}

func TestUpgrade_Config(t *testing.T) {
	i, _, source := newUpgrade(t)
	put(t, i, appliedConfig, "[click]\nmiddle = [\"space\"]\n")
	if p := mustPlan(t, i, source); p.ConfigProblem != nil {
		t.Errorf("a working config was rejected: %v", p.ConfigProblem)
	}

	const broken = "[move]\nremoved_setting = [\"x\"]\n"
	put(t, i, appliedConfig, broken)
	p := mustPlan(t, i, source)
	if p.ConfigProblem == nil {
		t.Fatal("a broken config was accepted")
	}
	if err := i.Upgrade(p); err != nil {
		t.Fatal(err)
	}
	expectFile(t, i, oldConfig, broken)
	if i.exists(appliedConfig) {
		t.Error("the broken config is still in use")
	}

	if err := os.Symlink("/etc/hostname", i.path(appliedConfig)); err != nil {
		t.Fatal(err)
	}
	if _, err := i.PlanUpgrade(source); err == nil {
		t.Error("followed a link from the service's directory")
	}
}
