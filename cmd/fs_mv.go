package cmd

import (
	"context"
	"fmt"

	"github.com/spf13/cobra"
)

var fsMvDryRun bool

var fsMvCmd = &cobra.Command{
	Use:   "mv <src...> <target-dir>",
	Short: "Move objects in batch into a target directory (accepts paths or id:<fid>)",
	Args:  cobra.MinimumNArgs(2),
	RunE: func(cmd *cobra.Command, args []string) error {
		ctx := context.Background()
		session, err := initFsSession(ctx, cmd)
		if err != nil {
			return err
		}

		targetDir := args[len(args)-1]
		sources := args[:len(args)-1]

		if fsMvDryRun {
			plan, err := session.PlanMv(ctx, targetDir, sources...)
			if err != nil {
				return err
			}
			if globalJSON {
				writeJSONSuccess(cmd, map[string]any{
					"dry_run":   true,
					"target":    toEntryJSON(plan.Target),
					"planned":   toEntriesJSON(plan.Planned),
					"conflicts": plan.Conflicts,
				})
				return nil
			}
			fmt.Fprintf(outWriter(), "mv plan for %s: %d move(s), %d conflict(s)\n", targetDir, len(plan.Planned), len(plan.Conflicts))
			return nil
		}

		entries, err := session.Mv(ctx, targetDir, sources...)
		if err != nil {
			return err
		}
		if globalJSON {
			items := toEntriesJSON(entries)
			writeJSONSuccess(cmd, map[string]any{
				"dry_run": false,
				"target":  targetDir,
				"count":   len(items),
				"moved":   items,
			})
			return nil
		}
		for _, e := range entries {
			fmt.Fprintf(outWriter(), "moved: %s\n", e.Name)
		}
		return nil
	},
}

func init() {
	fsMvCmd.Flags().BoolVar(&fsMvDryRun, "dry-run", false, "plan moves and detect conflicts without applying them")
}
