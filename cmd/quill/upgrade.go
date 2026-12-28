package main

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/spf13/cobra"

	"github.com/smalik2811/quill/internal/setup"
	"github.com/smalik2811/quill/internal/version"
)

const installedPath = "/usr/local/bin/quill"

func newVersionCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "version",
		Short: "Print the version",
		Args:  cobra.NoArgs,
		Run: func(cmd *cobra.Command, _ []string) {
			// Upgrades parse this.
			fmt.Fprintln(cmd.OutOrStdout(), "quill "+version.Current)
		},
	}
}

func newUpgradeCommand() *cobra.Command {
	var dryRun, defaultConfig bool
	cmd := &cobra.Command{
		Use:   "upgrade [new quill binary]",
		Short: "Replace the installed Quill with a newer one (needs root)",
		Long: `Replace the installed Quill with a newer one. These do the same:

  sudo quill upgrade ./build/quill
  sudo ./build/quill upgrade

Only what changed is replaced. If the new version does not keep running, the
previous one is put back.`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			self, err := os.Executable()
			if err != nil {
				return err
			}
			if len(args) == 1 && !sameFile(args[0], self) {
				// The new version knows best which files it needs.
				return handOver(args[0], dryRun, defaultConfig)
			}
			if sameFile(self, installedPath) {
				return fmt.Errorf("this is the installed Quill (%s); say which one to upgrade to, for example: sudo quill upgrade ./build/quill", version.Current)
			}
			out := cmd.OutOrStdout()
			installer := setup.New(out)
			var plan *setup.UpgradePlan
			makePlan := func() (err error) {
				if plan, err = installer.PlanUpgrade(self); err != nil {
					return err
				}
				if plan.UpToDate() {
					return setup.NothingToDo("Quill " + plan.To + " is already installed; nothing to do.")
				}
				return nil
			}

			if dryRun {
				if err := makePlan(); err != nil {
					return err
				}
				plan.Describe(out)
				if plan.ConfigProblem != nil {
					fmt.Fprintln(out, "The upgrade will ask whether to use the default keybindings or stop.")
				}
				fmt.Fprintln(out, "\nThis was a dry run; nothing was changed.")
				return nil
			}

			return setup.Exclusively("upgrade", makePlan, func() error {
				if err := firstError(setup.CheckPrerequisites, setup.CheckNoOtherCopy); err != nil {
					return err
				}
				plan.Describe(out)
				if plan.ConfigProblem != nil && !defaultConfig && !askUseDefaults(cmd.InOrStdin(), out) {
					return errors.New("upgrade stopped; nothing was changed")
				}
				fmt.Fprintln(out)
				if err := installer.Upgrade(plan); err != nil {
					return err
				}
				fmt.Fprintf(out, "\nQuill is now version %s.\n", plan.To)
				if plan.ConfigProblem != nil {
					fmt.Fprintln(out, "It uses the default keybindings. To bring yours back, fix your file with: quill config edit")
				}
				return nil
			})
		},
	}
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "show what would be done, without doing it (works without root)")
	cmd.Flags().BoolVar(&defaultConfig, "default-config", false, "use the default keybindings without asking if yours do not work with the new version")
	return cmd
}

// askUseDefaults returns false unless the user clearly agrees.
func askUseDefaults(in io.Reader, out io.Writer) bool {
	lines := bufio.NewScanner(in)
	for {
		fmt.Fprint(out, "\nUse the [d]efault keybindings, or [a]bort the upgrade? ")
		if !lines.Scan() {
			fmt.Fprintln(out)
			return false
		}
		switch strings.ToLower(strings.TrimSpace(lines.Text())) {
		case "d", "default", "defaults":
			return true
		case "a", "abort":
			return false
		}
	}
}

func handOver(binary string, dryRun, defaultConfig bool) error {
	path, err := filepath.Abs(binary)
	if err != nil {
		return err
	}
	if _, err := os.Stat(path); err != nil {
		return err
	}
	if setup.Version(path) == "" {
		return fmt.Errorf("%s is not a Quill binary that supports upgrading", path)
	}
	args := []string{path, "upgrade"}
	if dryRun {
		args = append(args, "--dry-run")
	}
	if defaultConfig {
		args = append(args, "--default-config")
	}
	return syscall.Exec(path, args, os.Environ())
}

func sameFile(a, b string) bool {
	x, errA := os.Stat(a)
	y, errB := os.Stat(b)
	return errA == nil && errB == nil && os.SameFile(x, y)
}
