package cmd

import (
	"context"

	"github.com/spf13/cobra"
)

var fsRenameCmd = &cobra.Command{
	Use:   "rename <path> <new-name>",
	Short: "Rename an object (basename only)",
	Args:  cobra.ExactArgs(2),
	RunE: func(cmd *cobra.Command, args []string) error {
		ctx := context.Background()
		session, err := initFsSession(ctx, cmd)
		if err != nil {
			return err
		}

		entry, err := session.Rename(ctx, args[0], args[1])
		if err != nil {
			return err
		}
		if globalJSON {
			writeJSONSuccess(cmd, toEntryJSON(entry))
			return nil
		}
		fprintEntry(outWriter(), entry)
		return nil
	},
}
