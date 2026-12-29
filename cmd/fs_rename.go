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
	"strings"

	"github.com/spf13/cobra"
	"github.com/zhifengle/rss2cloud/cloudfs"
)

var (
	fsRenameMapFile      string
	fsRenameStdin        bool
	fsRenameDryRun       bool
	fsRenameSaveRollback string
)

func normalizeBatchRenameID(raw string) (string, error) {
	if !strings.HasPrefix(raw, "id:") {
		return raw, nil
	}
	id, ok := cloudfs.ParseEntryIDRef(raw)
	if !ok {
		return "", newCLIError(ExitInvalidArgs, "INVALID_ARGS", fmt.Sprintf("invalid entry id reference %q", raw), nil)
	}
	return id, nil
}

func parseBatchRenameInputs(raw []byte) ([]cloudfs.BatchRenameInput, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return nil, newCLIError(ExitInvalidArgs, "INVALID_ARGS", "rename batch input is empty", nil)
	}
	if trimmed[0] == '[' {
		var inputs []cloudfs.BatchRenameInput
		if err := json.Unmarshal(trimmed, &inputs); err != nil {
			return nil, newCLIError(ExitInvalidArgs, "INVALID_ARGS", fmt.Sprintf("invalid rename array JSON: %v", err), err)
		}
		for i := range inputs {
			if inputs[i].ID == "" {
				continue
			}
			id, err := normalizeBatchRenameID(inputs[i].ID)
			if err != nil {
				return nil, err
			}
			inputs[i].ID = id
		}
		return inputs, nil
	}
	if trimmed[0] == '{' {
		var mapping map[string]string
		if err := json.Unmarshal(trimmed, &mapping); err != nil {
			return nil, newCLIError(ExitInvalidArgs, "INVALID_ARGS", fmt.Sprintf("invalid rename map JSON: %v", err), err)
		}
		keys := make([]string, 0, len(mapping))
		for k := range mapping {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		inputs := make([]cloudfs.BatchRenameInput, 0, len(keys))
		for _, rawID := range keys {
			id, err := normalizeBatchRenameID(rawID)
			if err != nil {
				return nil, err
			}
			inputs = append(inputs, cloudfs.BatchRenameInput{ID: id, NewName: mapping[rawID]})
		}
		return inputs, nil
	}
	return nil, newCLIError(ExitInvalidArgs, "INVALID_ARGS", "rename batch input must be a JSON array or {id: new_name} object", nil)
}

func saveRenameRollback(path string, rollback map[string]string) error {
	if path == "" || len(rollback) == 0 {
		return nil
	}
	dir := filepath.Dir(path)
	if dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
	}
	encoded, _ := json.MarshalIndent(rollback, "", "  ")
	return os.WriteFile(path, append(encoded, '\n'), 0o600)
}

var fsRenameCmd = &cobra.Command{
	Use:   "rename [<target> <new-name>]",
	Short: "Rename one object or batch rename via --map / --stdin (supports id:<fid>)",
	RunE: func(cmd *cobra.Command, args []string) error {
		batchMode := fsRenameMapFile != "" || fsRenameStdin
		if batchMode {
			if len(args) != 0 {
				return newCLIError(ExitInvalidArgs, "INVALID_ARGS", "do not pass positional arguments with --map or --stdin", nil)
			}
			if (fsRenameMapFile == "") == !fsRenameStdin {
				return newCLIError(ExitInvalidArgs, "INVALID_ARGS", "specify exactly one of --map or --stdin", nil)
			}
			var (
				raw []byte
				err error
			)
			if fsRenameStdin {
				raw, err = io.ReadAll(inReader())
			} else {
				raw, err = os.ReadFile(fsRenameMapFile)
			}
			if err != nil {
				return newCLIError(ExitInvalidArgs, "INVALID_ARGS", fmt.Sprintf("read rename input: %v", err), err)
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
			res, err := session.BatchRename(ctx, inputs, fsRenameDryRun)
			if err != nil {
				return err
			}
			if !fsRenameDryRun {
				if err := saveRenameRollback(fsRenameSaveRollback, res.Rollback); err != nil {
					return fmt.Errorf("rename applied, but failed to write rollback file %s: %w", fsRenameSaveRollback, err)
				}
			}
			if globalJSON {
				writeJSONSuccess(cmd, res)
				return nil
			}
			if fsRenameDryRun {
				fmt.Fprintf(outWriter(), "rename plan: %d planned, %d skipped, %d conflict(s)\n",
					len(res.Planned), len(res.Skipped), len(res.Conflicts))
				return nil
			}
			fmt.Fprintf(outWriter(), "rename applied: %d renamed, %d skipped\n",
				len(res.Applied), len(res.Skipped))
			return nil
		}

		if len(args) != 2 {
			return newCLIError(ExitInvalidArgs, "INVALID_ARGS", "usage: fs rename <target> <new-name> OR fs rename (--map <file> | --stdin)", nil)
		}

		ctx := context.Background()
		session, err := initFsSession(ctx, cmd)
		if err != nil {
			return err
		}

		if fsRenameDryRun {
			item := cloudfs.BatchRenameInput{NewName: args[1]}
			if id, ok := cloudfs.ParseEntryIDRef(args[0]); ok {
				item.ID = id
			} else {
				item.Path = args[0]
			}
			res, err := session.BatchRename(ctx, []cloudfs.BatchRenameInput{item}, true)
			if err != nil {
				return err
			}
			if globalJSON {
				writeJSONSuccess(cmd, res)
				return nil
			}
			fmt.Fprintf(outWriter(), "rename plan: %d planned, %d skipped, %d conflict(s)\n",
				len(res.Planned), len(res.Skipped), len(res.Conflicts))
			return nil
		}

		var oldEntry cloudfs.Entry
		if fsRenameSaveRollback != "" {
			oldEntry, _, err = session.Resolve(ctx, args[0])
			if err != nil {
				return err
			}
		}
		entry, err := session.Rename(ctx, args[0], args[1])
		if err != nil {
			return err
		}
		if fsRenameSaveRollback != "" && oldEntry.Name != entry.Name {
			if err := saveRenameRollback(fsRenameSaveRollback, map[string]string{oldEntry.ID: oldEntry.Name}); err != nil {
				return fmt.Errorf("rename applied, but failed to write rollback file %s: %w", fsRenameSaveRollback, err)
			}
		}
		if globalJSON {
			writeJSONSuccess(cmd, toEntryJSON(entry))
			return nil
		}
		fprintEntry(outWriter(), entry)
		return nil
	},
}

func init() {
	fsRenameCmd.Flags().StringVar(&fsRenameMapFile, "map", "", "JSON file describing batch rename entries (array or {id: new_name} map)")
	fsRenameCmd.Flags().BoolVar(&fsRenameStdin, "stdin", false, "read batch rename JSON from stdin")
	fsRenameCmd.Flags().BoolVar(&fsRenameDryRun, "dry-run", false, "validate and preview without renaming")
	fsRenameCmd.Flags().StringVar(&fsRenameSaveRollback, "save-rollback", "", "write rollback {id: old_name} JSON map after applying")
}
