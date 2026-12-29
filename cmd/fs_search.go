package cmd

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/spf13/cobra"
	"github.com/zhifengle/rss2cloud/cloudfs"
)

var (
	fsSearchType        string
	fsSearchExt         string
	fsSearchIncludeDirs bool
	fsSearchLimit       int
)

func parseFileTypeFlag(raw string) (int, string, error) {
	v := strings.ToLower(strings.TrimSpace(raw))
	switch v {
	case "", "all", "0":
		return 0, "all", nil
	case "doc", "document", "1":
		return 1, "doc", nil
	case "image", "2":
		return 2, "image", nil
	case "audio", "3":
		return 3, "audio", nil
	case "video", "4":
		return 4, "video", nil
	case "archive", "5":
		return 5, "archive", nil
	case "app", "software", "6":
		return 6, "app", nil
	case "book", "7":
		return 7, "book", nil
	default:
		if n, err := strconv.Atoi(v); err == nil {
			return 0, "", newCLIError(ExitInvalidArgs, "INVALID_ARGS", fmt.Sprintf("invalid --type %d: must be 0-7 or all|doc|image|audio|video|archive|app|book", n), nil)
		}
		return 0, "", newCLIError(ExitInvalidArgs, "INVALID_ARGS", fmt.Sprintf("invalid --type %q: must be 0-7 or all|doc|image|audio|video|archive|app|book", raw), nil)
	}
}

var fsSearchCmd = &cobra.Command{
	Use:   "search <search-root> <keyword>",
	Short: "Search files under a cloud directory (read-only; root accepts path or id:<fid>)",
	Args:  cobra.ExactArgs(2),
	RunE: func(cmd *cobra.Command, args []string) error {
		keyword := strings.TrimSpace(args[1])
		if keyword == "" {
			return newCLIError(ExitInvalidArgs, "INVALID_ARGS", "keyword must not be empty", nil)
		}
		fileType, typeName, err := parseFileTypeFlag(fsSearchType)
		if err != nil {
			return err
		}
		if fsSearchExt != "" && fileType > 0 {
			return newCLIError(ExitInvalidArgs, "INVALID_ARGS", "--type and --ext are mutually exclusive", nil)
		}
		if fsSearchLimit < 0 {
			return newCLIError(ExitInvalidArgs, "INVALID_ARGS", "--limit must be >= 0", nil)
		}

		ctx := context.Background()
		session, err := initFsSession(ctx, cmd)
		if err != nil {
			return err
		}
		entries, err := session.Search(ctx, args[0], keyword, cloudfs.SearchOptions{
			FileType:           fileType,
			ExtName:            fsSearchExt,
			IncludeDirectories: fsSearchIncludeDirs,
		})
		if err != nil {
			return err
		}

		total := len(entries)
		truncated := false
		if fsSearchLimit > 0 && len(entries) > fsSearchLimit {
			entries = entries[:fsSearchLimit]
			truncated = true
		}

		if globalJSON {
			items := toEntriesJSON(entries)
			writeJSONSuccess(cmd, map[string]any{
				"root":      args[0],
				"keyword":   keyword,
				"type":      typeName,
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
	fsSearchCmd.Flags().StringVar(&fsSearchType, "type", "all", "file type: all|doc|image|audio|video|archive|app|book or 0-7")
	fsSearchCmd.Flags().StringVar(&fsSearchExt, "ext", "", "file extension filter (mutually exclusive with --type)")
	fsSearchCmd.Flags().BoolVar(&fsSearchIncludeDirs, "include-dirs", false, "include matching directories")
	fsSearchCmd.Flags().IntVar(&fsSearchLimit, "limit", 0, "maximum number of results to return (0 = unlimited)")
	fsCmd.AddCommand(fsSearchCmd)
}
