package cmd

import (
	"context"
	"fmt"

	"github.com/spf13/cobra"
)

var fsPwdCmd = &cobra.Command{
	Use:   "pwd",
	Short: "Print current working directory",
	Args:  cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		ctx := context.Background()
		session, err := initFsSession(ctx, cmd)
		if err != nil {
			return err
		}
		if globalJSON {
			writeJSONSuccess(cmd, map[string]string{"cwd": session.Pwd()})
			return nil
		}
		fmt.Fprintln(outWriter(), session.Pwd())
		return nil
	},
}
