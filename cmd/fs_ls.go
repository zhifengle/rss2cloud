package cmd

import (
	"context"

	"github.com/spf13/cobra"
)

var fsLsCmd = &cobra.Command{
	Use:   "ls [path]",
	Short: "List directory contents",
	Args:  cobra.MaximumNArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		ctx := context.Background()
		session, err := initFsSession(ctx, cmd)
		if err != nil {
			return err
		}

		target := ""
		if len(args) > 0 {
			target = args[0]
		}

		entries, err := session.Ls(ctx, target)
		if err != nil {
			return err
		}
		if globalJSON {
			items := toEntriesJSON(entries)
			writeJSONSuccess(cmd, map[string]any{
				"count":     len(items),
				"total":     len(items),
				"truncated": false,
				"items":     items,
			})
			return nil
		}
		fprintEntries(outWriter(), entries)
		return nil
	},
}
