package cmd

import (
	"context"
	"fmt"

	"github.com/spf13/cobra"
)

var fsCpCmd = &cobra.Command{
	Use:   "cp <src...> <target-dir>",
	Short: "Copy objects in batch into a target directory (accepts paths or id:<fid>)",
	Args:  cobra.MinimumNArgs(2),
	RunE: func(cmd *cobra.Command, args []string) error {
		ctx := context.Background()
		session, err := initFsSession(ctx, cmd)
		if err != nil {
			return err
		}

		targetDir := args[len(args)-1]
		sources := args[:len(args)-1]

		if err := session.Cp(ctx, targetDir, sources...); err != nil {
			return err
		}
		if globalJSON {
			writeJSONSuccess(cmd, map[string]any{
				"copied": len(sources),
				"target": targetDir,
			})
			return nil
		}
		fmt.Fprintf(outWriter(), "copied %d object(s) to %s\n", len(sources), targetDir)
		return nil
	},
}
