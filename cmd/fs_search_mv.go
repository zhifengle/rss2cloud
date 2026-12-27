package cmd

import (
	"context"
	"fmt"
	"strings"

	"github.com/spf13/cobra"
	"github.com/zhifengle/rss2cloud/cloudfs"
)

var (
	fsSearchMvType int
	fsSearchMvExt  string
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
		if fsSearchMvType < 0 || fsSearchMvType > 7 {
			return newCLIError(ExitInvalidArgs, "INVALID_ARGS", fmt.Sprintf("invalid --type %d: must be 0-7", fsSearchMvType), nil)
		}
		if fsSearchMvExt != "" && fsSearchMvType > 0 {
			return newCLIError(ExitInvalidArgs, "INVALID_ARGS", "--type and --ext are mutually exclusive", nil)
		}

		ctx := context.Background()
		session, err := initFsSession(ctx, cmd)
		if err != nil {
			return err
		}

		searchRoot := args[0]
		targetDir := args[2]

		entries, err := session.SearchMove(ctx, searchRoot, keyword, targetDir, cloudfs.SearchOptions{
			FileType: fsSearchMvType,
			ExtName:  fsSearchMvExt,
		})
		if err != nil {
			return err
		}

		if globalJSON {
			items := toEntriesJSON(entries)
			writeJSONSuccess(cmd, map[string]any{
				"root":    searchRoot,
				"keyword": keyword,
				"target":  targetDir,
				"count":   len(items),
				"moved":   items,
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
	fsSearchMvCmd.Flags().IntVar(&fsSearchMvType, "type", 0, "file type filter: 0 all, 1 document, 2 image, 3 audio, 4 video, 5 archive, 6 software, 7 book")
	fsSearchMvCmd.Flags().StringVar(&fsSearchMvExt, "ext", "", "file extension filter (mutually exclusive with --type)")
}
