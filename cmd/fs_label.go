package cmd

import (
	"context"
	"fmt"
	"strings"

	"github.com/spf13/cobra"
)

var (
	fsLabelColor      string
	fsLabelTagClear   bool
	fsLabelFilesLimit int
)

var validLabelColors = map[string]bool{
	"":       true,
	"blank":  true,
	"red":    true,
	"orange": true,
	"yellow": true,
	"green":  true,
	"blue":   true,
	"purple": true,
	"gray":   true,
	"grey":   true,
}

func validateLabelColor(raw string) (string, error) {
	c := strings.ToLower(strings.TrimSpace(raw))
	if !validLabelColors[c] {
		return "", newCLIError(ExitInvalidArgs, "INVALID_ARGS",
			fmt.Sprintf("invalid --color %q: must be blank|red|orange|yellow|green|blue|purple|gray", raw), nil)
	}
	if c == "" {
		return "blank", nil
	}
	if c == "grey" {
		return "gray", nil
	}
	return c, nil
}

var fsLabelCmd = &cobra.Command{
	Use:   "label",
	Short: "Manage cloud file labels and tagged entries",
}

var fsLabelListCmd = &cobra.Command{
	Use:   "list",
	Short: "List all labels",
	Args:  cobra.NoArgs,
	RunE: func(cmd *cobra.Command, _ []string) error {
		ctx := context.Background()
		session, err := initFsSession(ctx, cmd)
		if err != nil {
			return err
		}
		labels, err := session.ListLabels(ctx)
		if err != nil {
			return err
		}
		if globalJSON {
			writeJSONSuccess(cmd, map[string]any{
				"count": len(labels),
				"items": labels,
			})
			return nil
		}
		for _, l := range labels {
			fmt.Fprintf(outWriter(), "%-12s  %-8s  %s\n", l.ID, l.Color, l.Name)
		}
		return nil
	},
}

var fsLabelCreateCmd = &cobra.Command{
	Use:   "create <name>",
	Short: "Create a new label",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		color, err := validateLabelColor(fsLabelColor)
		if err != nil {
			return err
		}
		ctx := context.Background()
		session, err := initFsSession(ctx, cmd)
		if err != nil {
			return err
		}
		lbl, err := session.CreateLabel(ctx, args[0], color)
		if err != nil {
			return err
		}
		if globalJSON {
			writeJSONSuccess(cmd, lbl)
			return nil
		}
		fmt.Fprintf(outWriter(), "created label: %s (%s, %s)\n", lbl.Name, lbl.ID, lbl.Color)
		return nil
	},
}

var fsLabelDeleteCmd = &cobra.Command{
	Use:   "delete <id-or-name>",
	Short: "Delete a label by ID or exact name",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		ctx := context.Background()
		session, err := initFsSession(ctx, cmd)
		if err != nil {
			return err
		}
		lbl, err := session.DeleteLabel(ctx, args[0])
		if err != nil {
			return err
		}
		if globalJSON {
			writeJSONSuccess(cmd, map[string]any{
				"deleted": lbl,
			})
			return nil
		}
		fmt.Fprintf(outWriter(), "deleted label: %s (%s)\n", lbl.Name, lbl.ID)
		return nil
	},
}

var fsLabelTagCmd = &cobra.Command{
	Use:   "tag <path> [label...]",
	Short: "Set labels on a cloud entry (or pass --clear to remove all labels)",
	Args:  cobra.MinimumNArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		labelRefs := args[1:]
		if fsLabelTagClear && len(labelRefs) > 0 {
			return newCLIError(ExitInvalidArgs, "INVALID_ARGS", "--clear cannot be combined with label arguments", nil)
		}
		if !fsLabelTagClear && len(labelRefs) == 0 {
			return newCLIError(ExitInvalidArgs, "INVALID_ARGS", "specify at least one label or pass --clear", nil)
		}
		ctx := context.Background()
		session, err := initFsSession(ctx, cmd)
		if err != nil {
			return err
		}
		entry, labels, err := session.SetLabels(ctx, args[0], labelRefs)
		if err != nil {
			return err
		}
		if globalJSON {
			writeJSONSuccess(cmd, map[string]any{
				"entry":  toEntryJSON(entry),
				"labels": labels,
			})
			return nil
		}
		fmt.Fprintf(outWriter(), "updated labels on %s (%d label(s))\n", entry.Name, len(labels))
		return nil
	},
}

var fsLabelFilesCmd = &cobra.Command{
	Use:   "files <id-or-name>",
	Short: "List cloud entries matching a label",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		if fsLabelFilesLimit < 0 {
			return newCLIError(ExitInvalidArgs, "INVALID_ARGS", "--limit must be >= 0", nil)
		}
		ctx := context.Background()
		session, err := initFsSession(ctx, cmd)
		if err != nil {
			return err
		}
		lbl, entries, err := session.ListByLabel(ctx, args[0])
		if err != nil {
			return err
		}
		total := len(entries)
		truncated := false
		if fsLabelFilesLimit > 0 && len(entries) > fsLabelFilesLimit {
			entries = entries[:fsLabelFilesLimit]
			truncated = true
		}
		if globalJSON {
			items := toEntriesJSON(entries)
			writeJSONSuccess(cmd, map[string]any{
				"label":     lbl,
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
	fsLabelCreateCmd.Flags().StringVar(&fsLabelColor, "color", "blank", "label color: blank|red|orange|yellow|green|blue|purple|gray")
	fsLabelTagCmd.Flags().BoolVar(&fsLabelTagClear, "clear", false, "remove all labels from the target entry")
	fsLabelFilesCmd.Flags().IntVar(&fsLabelFilesLimit, "limit", 0, "maximum number of results (0 = unlimited)")
	fsLabelCmd.AddCommand(fsLabelListCmd, fsLabelCreateCmd, fsLabelDeleteCmd, fsLabelTagCmd, fsLabelFilesCmd)
	fsCmd.AddCommand(fsLabelCmd)
}
