package cmd

import (
	"context"
	"fmt"

	"github.com/spf13/cobra"
)

var fsRmDryRun bool

var fsRmCmd = &cobra.Command{
	Use:   "rm <target...>",
	Short: "Delete objects in batch (moved to 115 recycle bin; accepts paths or id:<fid>)",
	Args:  cobra.MinimumNArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		ctx := context.Background()
		session, err := initFsSession(ctx, cmd)
		if err != nil {
			return err
		}

		if fsRmDryRun {
			planned, err := session.PlanRm(ctx, args...)
			if err != nil {
				return err
			}
			if globalJSON {
				items := toEntriesJSON(planned)
				writeJSONSuccess(cmd, map[string]any{
					"dry_run": true,
					"count":   len(items),
					"planned": items,
					"deleted": []entryJSON{},
				})
				return nil
			}
			for _, e := range planned {
				fmt.Fprintf(outWriter(), "would delete: %s\n", fallbackString(e.Name, e.ID))
			}
			return nil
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
			fmt.Fprintf(outWriter(), "deleted: %s\n", fallbackString(e.Name, e.ID))
		}
		return nil
	},
}

func init() {
	fsRmCmd.Flags().BoolVar(&fsRmDryRun, "dry-run", false, "resolve and list targets without deleting them")
}
