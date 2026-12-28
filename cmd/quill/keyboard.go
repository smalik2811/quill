package main

import (
	"encoding/json"
	"fmt"
	"io"
	"strconv"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/smalik2811/quill/internal/quill"
)

func newKeyboardCommand() *cobra.Command {
	var asJSON bool
	show := func(cmd *cobra.Command, _ []string) error {
		list, err := quill.Keyboards()
		if err != nil {
			return err
		}
		if asJSON {
			return json.NewEncoder(cmd.OutOrStdout()).Encode(list)
		}
		return printKeyboards(cmd.OutOrStdout(), list)
	}

	cmd := &cobra.Command{
		Use:   "keyboard",
		Short: "Show or choose the keyboard Quill uses",
		Args:  cobra.NoArgs,
		RunE:  show,
	}
	list := &cobra.Command{
		Use:   "list",
		Short: "List the connected keyboards",
		Args:  cobra.NoArgs,
		RunE:  show,
	}
	list.Flags().BoolVar(&asJSON, "json", false, "print JSON")

	choose := &cobra.Command{
		Use:   "select <number|id|auto>",
		Short: "Use this keyboard now and whenever it is connected",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			current, err := quill.Keyboards()
			if err != nil {
				return err
			}
			id, name, err := resolveKeyboard(current, args[0])
			if err != nil {
				return err
			}
			if _, err := quill.SelectKeyboard(id); err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Quill will use: %s\n", name)
			return nil
		},
	}
	cmd.AddCommand(list, choose)
	return cmd
}

// resolveKeyboard accepts what `quill keyboard` prints: a row number, an ID, or auto.
func resolveKeyboard(list quill.KeyboardList, arg string) (id, name string, err error) {
	if arg == "auto" {
		return "", "whichever keyboard it finds first", nil
	}
	for i, kb := range list.Keyboards {
		if arg == kb.ID || arg == strconv.Itoa(i+1) {
			return kb.ID, kb.Name, nil
		}
	}
	return "", "", fmt.Errorf("no keyboard %q; see the list with: quill keyboard", arg)
}

func printKeyboards(out io.Writer, list quill.KeyboardList) error {
	if len(list.Keyboards) == 0 {
		fmt.Fprintln(out, "No keyboard is connected.")
		return nil
	}
	w := tabwriter.NewWriter(out, 0, 0, 3, ' ', 0)
	for i, kb := range list.Keyboards {
		note := ""
		switch {
		case kb.Active && list.Automatic:
			note = "in use (automatic)"
		case kb.Active:
			note = "in use"
		case kb.Selected:
			note = "chosen, but not in use"
		}
		fmt.Fprintf(w, "  %d\t%s\t%s\t%s\n", i+1, kb.Name, kb.Connection, note)
	}
	if err := w.Flush(); err != nil {
		return err
	}
	fmt.Fprintln(out, "\nChoose one with: quill keyboard select <number>, or: quill keyboard select auto")
	return nil
}
