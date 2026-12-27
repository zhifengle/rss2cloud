package cmd

import (
	"context"
	"fmt"

	"github.com/spf13/cobra"
)

var fsStarListLimit int

var fsStarCmd = &cobra.Command{
	Use:   "star",
	Short: "Manage starred cloud entries",
}

var fsStarAddCmd = &cobra.Command{
	Use:   "add <path...>",
	Short: "Star one or more cloud entries",
	Args:  cobra.MinimumNArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		ctx := context.Background()
		session, err := initFsSession(ctx, cmd)
		if err != nil {
			return err
		}
		entries, err := session.SetStar(ctx, true, args...)
		if err != nil {
			return err
		}
		if globalJSON {
			items := toEntriesJSON(entries)
			writeJSONSuccess(cmd, map[string]any{
				"starred": true,
				"count":   len(items),
				"items":   items,
			})
			return nil
		}
		for _, e := range entries {
			fmt.Fprintf(outWriter(), "starred: %s\n", e.Name)
		}
		return nil
	},
}

var fsStarRemoveCmd = &cobra.Command{
	Use:   "remove <path...>",
	Short: "Remove star from one or more cloud entries",
	Args:  cobra.MinimumNArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		ctx := context.Background()
		session, err := initFsSession(ctx, cmd)
		if err != nil {
			return err
		}
		entries, err := session.SetStar(ctx, false, args...)
		if err != nil {
			return err
		}
		if globalJSON {
			items := toEntriesJSON(entries)
			writeJSONSuccess(cmd, map[string]any{
				"starred": false,
				"count":   len(items),
				"items":   items,
			})
			return nil
		}
		for _, e := range entries {
			fmt.Fprintf(outWriter(), "unstarred: %s\n", e.Name)
		}
		return nil
	},
}

var fsStarListCmd = &cobra.Command{
	Use:   "list",
	Short: "List starred cloud entries",
	Args:  cobra.NoArgs,
	RunE: func(cmd *cobra.Command, _ []string) error {
		if fsStarListLimit < 0 {
			return newCLIError(ExitInvalidArgs, "INVALID_ARGS", "--limit must be >= 0", nil)
		}
		ctx := context.Background()
		session, err := initFsSession(ctx, cmd)
		if err != nil {
			return err
		}
		entries, err := session.ListStarred(ctx)
		if err != nil {
			return err
		}
		total := len(entries)
		truncated := false
		if fsStarListLimit > 0 && len(entries) > fsStarListLimit {
			entries = entries[:fsStarListLimit]
			truncated = true
		}
		if globalJSON {
			items := toEntriesJSON(entries)
			writeJSONSuccess(cmd, map[string]any{
				"count":     len(items),
				"total":     total,
				"truncated": truncated,
				"items":     items,
			})
			return nil
		}
		fprintEntries(outWriter(), entries)
		return nil
	},
}

func init() {
	fsStarListCmd.Flags().IntVar(&fsStarListLimit, "limit", 0, "maximum number of results (0 = unlimited)")
	fsStarCmd.AddCommand(fsStarAddCmd, fsStarRemoveCmd, fsStarListCmd)
	fsCmd.AddCommand(fsStarCmd)
}
