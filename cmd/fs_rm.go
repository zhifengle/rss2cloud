package cmd

import (
	"context"
	"fmt"

	"github.com/spf13/cobra"
)

var fsRmForce bool

var fsRmCmd = &cobra.Command{
	Use:   "rm <path...>",
	Short: "Delete objects",
	Args:  cobra.MinimumNArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		ctx := context.Background()
		session, err := initFsSession(ctx, cmd)
		if err != nil {
			return err
		}

		deleted, err := session.RmEntries(ctx, args...)
		if err != nil {
			return err
		}
		if globalJSON {
			items := toEntriesJSON(deleted)
			writeJSONSuccess(cmd, map[string]any{
				"dry_run": false,
				"count":   len(items),
				"deleted": items,
			})
			return nil
		}
		for _, e := range deleted {
			fmt.Fprintf(outWriter(), "deleted: %s\n", e.Name)
		}
		return nil
	},
}

func init() {
	fsRmCmd.Flags().BoolVar(&fsRmForce, "force", false, "skip confirmation (reserved)")
}
