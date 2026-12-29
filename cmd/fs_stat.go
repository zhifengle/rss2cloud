package cmd

import (
	"context"

	"github.com/spf13/cobra"
)

var fsStatCmd = &cobra.Command{
	Use:   "stat <target>",
	Short: "Show object metadata (accepts path or id:<fid>)",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		ctx := context.Background()
		session, err := initFsSession(ctx, cmd)
		if err != nil {
			return err
		}

		entry, err := session.Stat(ctx, args[0])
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
