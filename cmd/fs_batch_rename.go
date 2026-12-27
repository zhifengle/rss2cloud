package cmd

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"

	"github.com/spf13/cobra"
	"github.com/zhifengle/rss2cloud/cloudfs"
)

var (
	fsBatchRenameMapFile      string
	fsBatchRenameStdin        bool
	fsBatchRenameDryRun       bool
	fsBatchRenameSaveRollback string
)

func parseBatchRenameInputs(raw []byte) ([]cloudfs.BatchRenameInput, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return nil, newCLIError(ExitInvalidArgs, "INVALID_ARGS", "batch-rename input is empty", nil)
	}
	if trimmed[0] == '[' {
		var inputs []cloudfs.BatchRenameInput
		if err := json.Unmarshal(trimmed, &inputs); err != nil {
			return nil, newCLIError(ExitInvalidArgs, "INVALID_ARGS", fmt.Sprintf("invalid batch-rename array JSON: %v", err), err)
		}
		return inputs, nil
	}
	if trimmed[0] == '{' {
		var mapping map[string]string
		if err := json.Unmarshal(trimmed, &mapping); err != nil {
			return nil, newCLIError(ExitInvalidArgs, "INVALID_ARGS", fmt.Sprintf("invalid batch-rename map JSON: %v", err), err)
		}
		keys := make([]string, 0, len(mapping))
		for k := range mapping {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		inputs := make([]cloudfs.BatchRenameInput, 0, len(keys))
		for _, id := range keys {
			inputs = append(inputs, cloudfs.BatchRenameInput{ID: id, NewName: mapping[id]})
		}
		return inputs, nil
	}
	return nil, newCLIError(ExitInvalidArgs, "INVALID_ARGS", "batch-rename input must be a JSON array or {id: new_name} object", nil)
}

var fsBatchRenameCmd = &cobra.Command{
	Use:   "batch-rename",
	Short: "Batch rename entries with cycle/collision preflight and rollback export",
	Args:  cobra.NoArgs,
	RunE: func(cmd *cobra.Command, _ []string) error {
		if (fsBatchRenameMapFile == "") == !fsBatchRenameStdin {
			return newCLIError(ExitInvalidArgs, "INVALID_ARGS", "specify exactly one of --map or --stdin", nil)
		}
		var (
			raw []byte
			err error
		)
		if fsBatchRenameStdin {
			raw, err = io.ReadAll(inReader())
		} else {
			raw, err = os.ReadFile(fsBatchRenameMapFile)
		}
		if err != nil {
			return newCLIError(ExitInvalidArgs, "INVALID_ARGS", fmt.Sprintf("read batch-rename input: %v", err), err)
		}
		inputs, err := parseBatchRenameInputs(raw)
		if err != nil {
			return err
		}

		ctx := context.Background()
		session, err := initFsSession(ctx, cmd)
		if err != nil {
			return err
		}
		res, err := session.BatchRename(ctx, inputs, fsBatchRenameDryRun)
		if err != nil {
			return err
		}

		if fsBatchRenameSaveRollback != "" && !fsBatchRenameDryRun && len(res.Rollback) > 0 {
			dir := filepath.Dir(fsBatchRenameSaveRollback)
			if dir != "" && dir != "." {
				if mkErr := os.MkdirAll(dir, 0o755); mkErr != nil {
					return mkErr
				}
			}
			encoded, _ := json.MarshalIndent(res.Rollback, "", "  ")
			if writeErr := os.WriteFile(fsBatchRenameSaveRollback, append(encoded, '\n'), 0o600); writeErr != nil {
				return writeErr
			}
		}

		if globalJSON {
			writeJSONSuccess(cmd, res)
			return nil
		}
		if fsBatchRenameDryRun {
			fmt.Fprintf(outWriter(), "batch-rename plan: %d planned, %d skipped, %d conflict(s)\n",
				len(res.Planned), len(res.Skipped), len(res.Conflicts))
			return nil
		}
		fmt.Fprintf(outWriter(), "batch-rename applied: %d renamed, %d skipped\n",
			len(res.Applied), len(res.Skipped))
		return nil
	},
}

func init() {
	fsBatchRenameCmd.Flags().StringVar(&fsBatchRenameMapFile, "map", "", "JSON file describing rename entries (array or {id: new_name} map)")
	fsBatchRenameCmd.Flags().BoolVar(&fsBatchRenameStdin, "stdin", false, "read batch-rename JSON from stdin")
	fsBatchRenameCmd.Flags().BoolVar(&fsBatchRenameDryRun, "dry-run", false, "validate and preview without renaming")
	fsBatchRenameCmd.Flags().StringVar(&fsBatchRenameSaveRollback, "save-rollback", "", "write rollback {id: old_name} JSON map after applying")
	fsCmd.AddCommand(fsBatchRenameCmd)
}
