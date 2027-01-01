package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"github.com/smalik2811/quill/internal/quill"
)

func newConfigCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "config",
		Short: "Customize the keys and the timeout",
		Long: `Customize the keys and the timeout. The quickest way is:

  quill config edit

It creates ~/.config/quill/config.toml if needed, opens it in your editor, and
applies it when you close the editor.`,
		Args: cobra.NoArgs,
	}

	var force bool
	initCmd := &cobra.Command{
		Use:   "init",
		Short: "Create a config file with the defaults",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			path, err := configPath()
			if err != nil {
				return err
			}
			if err := writeDefaultConfig(path, force); err != nil {
				if errors.Is(err, os.ErrExist) {
					return fmt.Errorf("%s already exists; replace it with: quill config init --force", path)
				}
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Created %s\nEdit it, then run: quill config apply\n", path)
			return nil
		},
	}
	initCmd.Flags().BoolVar(&force, "force", false, "replace an existing file")

	edit := &cobra.Command{
		Use:   "edit",
		Short: "Edit the config file and apply it",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			path, err := configPath()
			if err != nil {
				return err
			}
			if err := writeDefaultConfig(path, false); err != nil && !errors.Is(err, os.ErrExist) {
				return err
			}
			if err := openEditor(path); err != nil {
				return err
			}
			if err := applyConfig(cmd, path); err != nil {
				return fmt.Errorf("%w\n\nYour file is saved. Fix it with: quill config edit", err)
			}
			return nil
		},
	}

	apply := &cobra.Command{
		Use:   "apply [file]",
		Short: "Check the config file and use it from now on",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			path, err := configPathOr(args)
			if err != nil {
				return err
			}
			return applyConfig(cmd, path)
		},
	}

	check := &cobra.Command{
		Use:   "check [file]",
		Short: "Check the config file without using it",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			path, err := configPathOr(args)
			if err != nil {
				return err
			}
			if _, err := readConfig(path); err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "%s is fine.\n", path)
			return nil
		},
	}

	show := &cobra.Command{
		Use:   "show",
		Short: "Print the config Quill is using",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			text, err := quill.AppliedConfig()
			if err != nil {
				return err
			}
			fmt.Fprint(cmd.OutOrStdout(), text)
			return nil
		},
	}

	reset := &cobra.Command{
		Use:   "reset",
		Short: "Go back to the default settings, keeping your file",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := quill.ApplyConfig(quill.DefaultConfig); err != nil {
				return err
			}
			fmt.Fprintln(cmd.OutOrStdout(), "Quill is using the default settings. Your config file was not changed.")
			return nil
		},
	}

	keys := &cobra.Command{
		Use:   "keys",
		Short: "List the key names you can use",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			fmt.Fprintln(cmd.OutOrStdout(), strings.Join(quill.KeyNames(), "\n"))
			return nil
		},
	}

	cmd.AddCommand(edit, initCmd, apply, check, show, reset, keys)
	return cmd
}

func configPathOr(args []string) (string, error) {
	if len(args) == 1 {
		return args[0], nil
	}
	return configPath()
}

func configPath() (string, error) {
	if os.Geteuid() == 0 {
		return "", errors.New("the config belongs to your own user; run this without sudo")
	}
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "quill", "config.toml"), nil
}

// writeDefaultConfig returns os.ErrExist rather than replace a file, unless forced.
func writeDefaultConfig(path string, force bool) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	flags := os.O_WRONLY | os.O_CREATE | os.O_EXCL
	if force {
		flags = os.O_WRONLY | os.O_CREATE | os.O_TRUNC
	}
	f, err := os.OpenFile(path, flags, 0o644)
	if err != nil {
		return err
	}
	_, err = f.WriteString(quill.DefaultConfig)
	return errors.Join(err, f.Close())
}

func readConfig(path string) (string, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return "", fmt.Errorf("%s does not exist; create it with: quill config init", path)
	}
	if err != nil {
		return "", err
	}
	if err := quill.CheckConfig(string(data)); err != nil {
		return "", fmt.Errorf("%s has problems:\n  %s", path, strings.ReplaceAll(err.Error(), "\n", "\n  "))
	}
	return string(data), nil
}

func applyConfig(cmd *cobra.Command, path string) error {
	text, err := readConfig(path)
	if err != nil {
		return err
	}
	if err := quill.ApplyConfig(text); err != nil {
		return err
	}
	fmt.Fprintln(cmd.OutOrStdout(), "Your settings are now in use.")
	return nil
}

func openEditor(path string) error {
	editor := os.Getenv("VISUAL")
	if editor == "" {
		editor = os.Getenv("EDITOR")
	}
	if editor == "" {
		editor = "nano"
	}
	// Through the shell, because these may hold arguments, such as "code --wait".
	c := exec.Command("sh", "-c", editor+` "$1"`, "sh", path)
	c.Stdin, c.Stdout, c.Stderr = os.Stdin, os.Stdout, os.Stderr
	if err := c.Run(); err != nil {
		return fmt.Errorf("editor %q failed: %w", editor, err)
	}
	return nil
}
