package cmd

import (
	"context"

	"github.com/spf13/cobra"
	"github.com/zhifengle/rss2cloud/cloudfs"
)

var fsMkdirParents bool

var fsMkdirCmd = &cobra.Command{
	Use:   "mkdir <path...>",
	Short: "Create one or more directories",
	Args:  cobra.MinimumNArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		ctx := context.Background()
		session, err := initFsSession(ctx, cmd)
		if err != nil {
			return err
		}

		created := make([]cloudfs.Entry, 0, len(args))
		for _, target := range args {
			var entry cloudfs.Entry
			if fsMkdirParents {
				entry, err = session.MkdirAll(ctx, target)
			} else {
				entry, err = session.Mkdir(ctx, target)
			}
			if err != nil {
				if len(created) > 0 {
					return &cloudfs.PartialError{Err: err, FailedAt: target, Applied: created}
				}
				return err
			}
			created = append(created, entry)
		}
		if globalJSON {
			if len(args) == 1 {
				writeJSONSuccess(cmd, toEntryJSON(created[0]))
				return nil
			}
			items := toEntriesJSON(created)
			writeJSONSuccess(cmd, map[string]any{
				"count":   len(items),
				"entries": items,
			})
			return nil
		}
		for _, e := range created {
			fprintEntry(outWriter(), e)
		}
		return nil
	},
}

func init() {
	fsMkdirCmd.Flags().BoolVarP(&fsMkdirParents, "parents", "p", false, "make parent directories as needed")
}
