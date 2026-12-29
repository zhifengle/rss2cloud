package cmd

import (
	"context"
	"fmt"
	"sort"

	"github.com/spf13/cobra"
	"github.com/zhifengle/rss2cloud/cloudfs"
)

var (
	fsLsDirsOnly  bool
	fsLsFilesOnly bool
	fsLsSort      string
	fsLsLimit     int
)

func filterAndSortEntries(entries []cloudfs.Entry, dirsOnly, filesOnly bool, sortBy string, limit int) ([]cloudfs.Entry, int, bool, error) {
	if limit < 0 {
		return nil, 0, false, newCLIError(ExitInvalidArgs, "INVALID_ARGS", "--limit must be >= 0", nil)
	}
	if dirsOnly && filesOnly {
		return nil, 0, false, newCLIError(ExitInvalidArgs, "INVALID_ARGS", "--dirs-only and --files-only are mutually exclusive", nil)
	}
	if sortBy != "" && sortBy != "name" && sortBy != "size" {
		return nil, 0, false, newCLIError(ExitInvalidArgs, "INVALID_ARGS", fmt.Sprintf("invalid --sort %q: must be name|size", sortBy), nil)
	}
	filtered := make([]cloudfs.Entry, 0, len(entries))
	for _, e := range entries {
		if dirsOnly && !e.IsDir() {
			continue
		}
		if filesOnly && e.IsDir() {
			continue
		}
		filtered = append(filtered, e)
	}
	switch sortBy {
	case "name":
		sort.SliceStable(filtered, func(i, j int) bool {
			return filtered[i].Name < filtered[j].Name
		})
	case "size":
		sort.SliceStable(filtered, func(i, j int) bool {
			if filtered[i].Size == filtered[j].Size {
				return filtered[i].Name < filtered[j].Name
			}
			return filtered[i].Size > filtered[j].Size
		})
	}
	total := len(filtered)
	truncated := false
	if limit > 0 && len(filtered) > limit {
		filtered = filtered[:limit]
		truncated = true
	}
	return filtered, total, truncated, nil
}

var fsLsCmd = &cobra.Command{
	Use:   "ls [target]",
	Short: "List directory contents (accepts path or id:<fid>)",
	Args:  cobra.MaximumNArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		if fsLsDirsOnly && fsLsFilesOnly {
			return newCLIError(ExitInvalidArgs, "INVALID_ARGS", "--dirs-only and --files-only are mutually exclusive", nil)
		}
		if fsLsSort != "" && fsLsSort != "name" && fsLsSort != "size" {
			return newCLIError(ExitInvalidArgs, "INVALID_ARGS", fmt.Sprintf("invalid --sort %q: must be name|size", fsLsSort), nil)
		}
		if fsLsLimit < 0 {
			return newCLIError(ExitInvalidArgs, "INVALID_ARGS", "--limit must be >= 0", nil)
		}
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
		filtered, total, truncated, err := filterAndSortEntries(entries, fsLsDirsOnly, fsLsFilesOnly, fsLsSort, fsLsLimit)
		if err != nil {
			return err
		}
		if globalJSON {
			items := toEntriesJSON(filtered)
			writeJSONSuccess(cmd, map[string]any{
				"count":     len(items),
				"total":     total,
				"truncated": truncated,
				"items":     items,
			})
			return nil
		}
		fprintEntries(outWriter(), filtered)
		return nil
	},
}

func init() {
	fsLsCmd.Flags().BoolVar(&fsLsDirsOnly, "dirs-only", false, "show only directories")
	fsLsCmd.Flags().BoolVar(&fsLsFilesOnly, "files-only", false, "show only files")
	fsLsCmd.Flags().StringVar(&fsLsSort, "sort", "", "sort order: name|size")
	fsLsCmd.Flags().IntVar(&fsLsLimit, "limit", 0, "maximum number of items to return (0 = unlimited)")
}
