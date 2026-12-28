package main

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/smalik2811/quill/internal/quill"
)

func newSpeedCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "speed [percent]",
		Short: "Show or set the pointer speed",
		Long: fmt.Sprintf(`Show or set the pointer speed, as a percentage of the normal speed.

%d is normal, and you can choose from %d to %d. The change is immediate and is
remembered.`, quill.NormalSpeed, quill.MinSpeed, quill.MaxSpeed),
		Example: "  quill speed        # show it\n  quill speed 120    # a little faster\n  quill speed 100    # back to normal",
		Args:    cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) == 0 {
				percent, err := quill.Speed()
				if err != nil {
					return err
				}
				fmt.Fprintf(cmd.OutOrStdout(), "Pointer speed: %d%%\n\nChange it with: quill speed <%d-%d>\n", percent, quill.MinSpeed, quill.MaxSpeed)
				return nil
			}
			percent, err := parseSpeed(args[0])
			if err != nil {
				return err
			}
			if err := quill.SetSpeed(percent); err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Pointer speed: %d%%\n", percent)
			return nil
		},
	}
}

func parseSpeed(arg string) (int, error) {
	percent, err := strconv.Atoi(strings.TrimSuffix(arg, "%"))
	if err != nil {
		return 0, fmt.Errorf("%q is not a whole number; try: quill speed %d", arg, quill.NormalSpeed)
	}
	return percent, nil
}
