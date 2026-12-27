package cmd

import (
	"context"
	"fmt"
	"strings"

	"github.com/spf13/cobra"
	"github.com/zhifengle/rss2cloud/cloudfs"
)

var (
	fsSearchMvType   string
	fsSearchMvExt    string
	fsSearchMvDryRun bool
)

var fsSearchMvCmd = &cobra.Command{
	Use:     "search-mv <search-root> <keyword> <target-dir>",
	Aliases: []string{"search_mv"},
	Short:   "Search files under a directory and move matches into a target directory",
	Args:    cobra.ExactArgs(3),
	RunE: func(cmd *cobra.Command, args []string) error {
		keyword := strings.TrimSpace(args[1])
		if keyword == "" {
			return newCLIError(ExitInvalidArgs, "INVALID_ARGS", "keyword must not be empty", nil)
		}
		fileType, _, err := parseFileTypeFlag(fsSearchMvType)
		if err != nil {
			return err
		}
		if fsSearchMvExt != "" && fileType > 0 {
			return newCLIError(ExitInvalidArgs, "INVALID_ARGS", "--type and --ext are mutually exclusive", nil)
		}

		ctx := context.Background()
		session, err := initFsSession(ctx, cmd)
		if err != nil {
			return err
		}

		searchRoot := args[0]
		targetDir := args[2]
		opts := cloudfs.SearchOptions{
			FileType: fileType,
			ExtName:  fsSearchMvExt,
		}

		plan, err := session.PlanSearchMove(ctx, searchRoot, keyword, targetDir, opts)
		if err != nil {
			return err
		}

		if fsSearchMvDryRun {
			if globalJSON {
				writeJSONSuccess(cmd, map[string]any{
					"dry_run":   true,
					"root":      searchRoot,
					"keyword":   keyword,
					"target":    targetDir,
					"matched":   toEntriesJSON(plan.Matched),
					"planned":   toEntriesJSON(plan.Planned),
					"moved":     []entryJSON{},
					"skipped":   toEntriesJSON(plan.Skipped),
					"conflicts": plan.Conflicts,
				})
				return nil
			}
			fmt.Fprintf(outWriter(), "search-mv plan: %d matched, %d planned, %d skipped, %d conflict(s)\n",
				len(plan.Matched), len(plan.Planned), len(plan.Skipped), len(plan.Conflicts))
			return nil
		}

		entries, err := session.SearchMove(ctx, searchRoot, keyword, targetDir, opts)
		if err != nil {
			return err
		}

		if globalJSON {
			items := toEntriesJSON(entries)
			writeJSONSuccess(cmd, map[string]any{
				"dry_run":   false,
				"root":      searchRoot,
				"keyword":   keyword,
				"target":    targetDir,
				"count":     len(items),
				"matched":   toEntriesJSON(plan.Matched),
				"moved":     items,
				"skipped":   toEntriesJSON(plan.Skipped),
				"conflicts": []cloudfs.MoveConflict{},
			})
			return nil
		}
		if len(entries) == 0 {
			fmt.Fprintf(outWriter(), "moved 0 matched file(s) to %s\n", targetDir)
			return nil
		}
		for _, entry := range entries {
			fmt.Fprintf(outWriter(), "moved: %s\n", entry.Name)
		}
		return nil
	},
}

func init() {
	fsSearchMvCmd.Flags().StringVar(&fsSearchMvType, "type", "all", "file type: all|doc|image|audio|video|archive|app|book or 0-7")
	fsSearchMvCmd.Flags().StringVar(&fsSearchMvExt, "ext", "", "file extension filter (mutually exclusive with --type)")
	fsSearchMvCmd.Flags().BoolVar(&fsSearchMvDryRun, "dry-run", false, "plan moves and detect conflicts without applying them")
}
