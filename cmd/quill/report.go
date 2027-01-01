package main

import (
	"errors"
	"fmt"
	"os"

	"github.com/spf13/cobra"

	"github.com/smalik2811/quill/internal/report"
)

func newReportCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "report",
		Short: "Print a crash report that is safe to share",
		Long: `Print a crash report that is safe to share.

It says where Quill crashed and on what system. It leaves out keys, device
names, user names and file paths. Nothing is sent anywhere.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			text, err := report.Generate()
			if errors.Is(err, report.ErrNoAccess) {
				return fmt.Errorf("your user may not read the service's log; run: sudo %s report", os.Args[0])
			}
			if err != nil {
				return err
			}
			fmt.Fprint(cmd.OutOrStdout(), text)
			fmt.Fprintf(cmd.ErrOrStderr(), "\nNothing has been sent. To report a bug, read the text above and paste it at:\n  %s\n", report.IssuesURL)
			return nil
		},
	}
}
