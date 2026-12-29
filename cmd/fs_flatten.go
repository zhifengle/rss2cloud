package cmd

import (
	"context"
	"fmt"

	"github.com/spf13/cobra"
	"github.com/zhifengle/rss2cloud/cloudfs"
)

var (
	fsFlattenDryRun        bool
	fsFlattenKeepEmptyDirs bool
)

var fsFlattenCmd = &cobra.Command{
	Use:   "flatten <dir>",
	Short: "Flatten descendant files into the target directory (accepts path or id:<fid>)",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		ctx := context.Background()
		session, err := initFsSession(ctx, cmd)
		if err != nil {
			return err
		}

		result, err := session.Flatten(ctx, args[0], cloudfs.FlattenOptions{
			DryRun:        fsFlattenDryRun,
			KeepEmptyDirs: fsFlattenKeepEmptyDirs,
		})
		if err != nil {
			if len(result.Moved) > 0 || len(result.RemovedDirs) > 0 {
				return withPartialDetails(err, map[string]any{
					"moved":        toEntriesJSON(result.Moved),
					"removed_dirs": toEntriesJSON(result.RemovedDirs),
				})
			}
			return err
		}

		if globalJSON {
			plannedMoves := make([]entryJSON, len(result.PlannedMoves))
			for i, m := range result.PlannedMoves {
				plannedMoves[i] = toEntryJSON(m.Source)
			}
			writeJSONSuccess(cmd, map[string]any{
				"target":           toEntryJSON(result.Target),
				"planned_moves":    plannedMoves,
				"planned_removals": toEntriesJSON(result.PlannedRemovals),
				"moved":            toEntriesJSON(result.Moved),
				"removed_dirs":     toEntriesJSON(result.RemovedDirs),
				"dry_run":          fsFlattenDryRun,
				"keep_empty_dirs":  fsFlattenKeepEmptyDirs,
			})
			return nil
		}

		if fsFlattenDryRun {
			fmt.Fprintf(
				outWriter(),
				"flatten plan for %s: %d move(s), %d directory removal(s)\n",
				args[0], len(result.PlannedMoves), len(result.PlannedRemovals),
			)
			return nil
		}

		fmt.Fprintf(
			outWriter(),
			"flattened %s: moved %d file(s), removed %d directory(s)\n",
			args[0], len(result.Moved), len(result.RemovedDirs),
		)
		return nil
	},
}

func init() {
	fsFlattenCmd.Flags().BoolVar(&fsFlattenDryRun, "dry-run", false, "plan flatten actions without applying them")
	fsFlattenCmd.Flags().BoolVar(&fsFlattenKeepEmptyDirs, "keep-empty-dirs", false, "do not remove emptied descendant directories")
}
