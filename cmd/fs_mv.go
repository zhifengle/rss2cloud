package cmd

import (
	"context"
	"fmt"

	"github.com/spf13/cobra"
)

var fsMvCmd = &cobra.Command{
	Use:   "mv <src...> <target-dir>",
	Short: "Move objects into a target directory",
	Args:  cobra.MinimumNArgs(2),
	RunE: func(cmd *cobra.Command, args []string) error {
		ctx := context.Background()
		session, err := initFsSession(ctx, cmd)
		if err != nil {
			return err
		}

		targetDir := args[len(args)-1]
		sources := args[:len(args)-1]

		entries, err := session.Mv(ctx, targetDir, sources...)
		if err != nil {
			return err
		}
		if globalJSON {
			items := toEntriesJSON(entries)
			writeJSONSuccess(cmd, map[string]any{
				"target": targetDir,
				"count":  len(items),
				"moved":  items,
			})
			return nil
		}
		for _, e := range entries {
			fmt.Fprintf(outWriter(), "moved: %s\n", e.Name)
		}
		return nil
	},
}
