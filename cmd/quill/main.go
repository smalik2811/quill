package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/spf13/cobra"

	"github.com/smalik2811/quill/internal/quill"
	"github.com/smalik2811/quill/internal/setup"
)

func main() {
	if err := newRootCommand().Execute(); err != nil {
		if done, ok := errors.AsType[setup.NothingToDo](err); ok {
			fmt.Println(done)
			return
		}
		// status has already explained the problem; just set the exit code.
		if !errors.Is(err, setup.ErrUnhealthy) {
			fmt.Fprintln(os.Stderr, "Error:", err)
		}
		os.Exit(1)
	}
}

// firstError runs checks in order, stopping at the first that fails.
func firstError(checks ...func() error) error {
	for _, check := range checks {
		if err := check(); err != nil {
			return err
		}
	}
	return nil
}

func newRootCommand() *cobra.Command {
	root := &cobra.Command{
		Use:           "quill",
		Short:         "Control the mouse pointer from your keyboard",
		Long:          "Control the mouse pointer from your keyboard.",
		Args:          cobra.NoArgs,
		SilenceUsage:  true,
		SilenceErrors: true,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return cmd.Help()
		},
	}
	root.AddCommand(
		newRunCommand(),
		newDaemonCommand(),
		newInstallCommand(),
		newUpgradeCommand(),
		newUninstallCommand(),
		newStartCommand(),
		newStopCommand(),
		newStatusCommand(),
		newReportCommand(),
		newKeyboardCommand(),
		newSpeedCommand(),
		newConfigCommand(),
		newWidgetCommand(),
		newGrantSessionCommand(),
		newVersionCommand(),
	)

	help := root.HelpFunc()
	root.SetHelpFunc(func(cmd *cobra.Command, args []string) {
		if cmd == root {
			printLogo(cmd.OutOrStdout())
		}
		help(cmd, args)
	})
	return root
}

func newRunCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "run",
		Short: "Run Quill in this terminal instead of as a service (needs root)",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := firstError(
				func() error { return checkCanRun(os.Args[0], setup.ServiceActive(), canReadDevices()) },
				quill.CheckNotRunning,
			); err != nil {
				return err
			}
			fmt.Fprintln(cmd.OutOrStdout(), "Quill is running in this terminal. Tap CapsLock to switch pointer mode, and press Ctrl+C to stop.")
			return run(quill.Options{})
		},
	}
}

// checkCanRun explains the usual reasons why Quill cannot run in a terminal.
func checkCanRun(self string, serviceActive, canRead bool) error {
	switch {
	case serviceActive:
		return fmt.Errorf(`Quill is already running as a service, so there is nothing to start.

To run this copy in the terminal instead:
  sudo %[1]s stop
  sudo %[1]s run
and to go back to the service afterwards:
  sudo %[1]s start`, self)
	case !canRead:
		return fmt.Errorf("Quill needs root to read your keyboard; run: sudo %s run", self)
	}
	return nil
}

func canReadDevices() bool {
	paths, _ := filepath.Glob("/dev/input/event*")
	for _, path := range paths {
		if f, err := os.Open(path); err == nil {
			f.Close()
			return true
		}
	}
	return len(paths) == 0 // then the problem is not access
}

func newDaemonCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "daemon",
		Short: "Run as a service, waiting for a keyboard if none is connected",
		Args:  cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			return run(quill.Options{Daemon: true})
		},
	}
}

func newInstallCommand() *cobra.Command {
	var noWidget bool
	cmd := &cobra.Command{
		Use:   "install",
		Short: "Install and start Quill as a system service (needs root)",
		Long:  "Install this binary as a system service running as its own unprivileged user.\nTo replace an installed version, use: quill upgrade",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			self, err := os.Executable()
			if err != nil {
				return err
			}
			return setup.Exclusively("install", func() error { return setup.CheckInstall(os.Args[0], self) }, func() error {
				if err := firstError(setup.CheckPrerequisites, setup.CheckNoOtherCopy); err != nil {
					return err
				}
				printLogo(cmd.OutOrStdout())
				installer := setup.New(cmd.OutOrStdout())
				installer.Widget = !noWidget
				if err := installer.Install(self); err != nil {
					return err
				}
				fmt.Fprintln(cmd.OutOrStdout(), "\nQuill is installed. Tap CapsLock to switch pointer mode; check it with: quill status")
				return nil
			})
		},
	}
	cmd.Flags().BoolVar(&noWidget, "no-widget", false, "do not add the mode widget to the Omarchy bar of logged-in users")
	return cmd
}

func newUninstallCommand() *cobra.Command {
	var purge bool
	cmd := &cobra.Command{
		Use:   "uninstall",
		Short: "Stop Quill and remove it from the system (needs root)",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return setup.Exclusively("uninstall", func() error { return setup.CheckUninstall(os.Args[0], purge) }, func() error {
				printLogo(cmd.OutOrStdout())
				if err := setup.New(cmd.OutOrStdout()).Uninstall(purge); err != nil {
					return err
				}
				fmt.Fprintln(cmd.OutOrStdout(), "\nQuill is uninstalled.")
				return nil
			})
		},
	}
	cmd.Flags().BoolVar(&purge, "purge", false, "also delete the quill user and /var/lib/quill")
	return cmd
}

func newStartCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "start",
		Short: "Start the installed service (needs root)",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return setup.Exclusively("start", setup.CheckStart, func() error {
				if err := setup.CheckNoOtherCopy(); err != nil {
					return err
				}
				if err := setup.New(cmd.OutOrStdout()).Start(); err != nil {
					return err
				}
				fmt.Fprintln(cmd.OutOrStdout(), "Quill started.")
				return nil
			})
		},
	}
}

func newStopCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "stop",
		Short: "Stop the service until the next boot (needs root)",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return setup.Exclusively("stop", setup.CheckStop, func() error {
				if err := setup.New(cmd.OutOrStdout()).Stop(); err != nil {
					return err
				}
				fmt.Fprintln(cmd.OutOrStdout(), "Quill stopped. It will start again at the next boot.")
				return nil
			})
		},
	}
}

func newStatusCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "status",
		Short: "Show whether Quill is running and what to do if it is not",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			printLogo(cmd.OutOrStdout())
			return setup.Status(cmd.OutOrStdout(), os.Args[0])
		},
	}
}

func newWidgetCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "widget",
		Short: "Add or remove the mode widget on your Omarchy bar",
		Args:  cobra.NoArgs,
	}

	var onlyIfNew, onlyUpdate bool
	install := &cobra.Command{
		Use:   "install",
		Short: "Install or update the widget and put it on your bar (run without sudo)",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			w, err := setup.NewWidget(cmd.OutOrStdout())
			if err != nil {
				return err
			}
			if onlyUpdate {
				return w.Update()
			}
			return w.Install(onlyIfNew)
		},
	}
	install.Flags().BoolVar(&onlyIfNew, "only-if-new", false, "when updating, do not put the widget back on the bar")
	install.Flags().BoolVar(&onlyUpdate, "only-update", false, "do nothing if the widget is not installed")

	remove := &cobra.Command{
		Use:   "remove",
		Short: "Take the widget off your bar and delete it (run without sudo)",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			w, err := setup.NewWidget(cmd.OutOrStdout())
			if err != nil {
				return err
			}
			return w.Remove()
		},
	}

	cmd.AddCommand(install, remove)
	return cmd
}

func newGrantSessionCommand() *cobra.Command {
	var revoke bool
	cmd := &cobra.Command{
		Use:   "grant-session",
		Short: "Let the daemon reach your Hyprland session (run automatically at login)",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if revoke {
				return setup.RevokeSession()
			}
			found, err := setup.GrantSession(10 * time.Second)
			if err == nil && !found {
				fmt.Fprintln(cmd.OutOrStdout(), "No Hyprland session found; nothing to do.")
			}
			return err
		},
	}
	cmd.Flags().BoolVar(&revoke, "revoke", false, "remove the access again")
	return cmd
}
