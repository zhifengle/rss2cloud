package cmd

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"
	"github.com/zhifengle/rss2cloud/cloudfs"
	"github.com/zhifengle/rss2cloud/p115"
)

var (
	fsUploadTo   string
	fsUploadName string
)

func validateLocalUploadFile(localPath, toDir, remoteName string) (name string, size int64, err error) {
	if strings.TrimSpace(toDir) == "" {
		return "", 0, newCLIError(ExitInvalidArgs, "INVALID_ARGS", "fs upload requires --to <cloud-dir>", nil)
	}
	info, statErr := os.Stat(localPath)
	if statErr != nil {
		return "", 0, newCLIError(ExitInvalidArgs, "INVALID_ARGS", fmt.Sprintf("stat local file: %v", statErr), statErr)
	}
	if info.IsDir() {
		return "", 0, newCLIError(ExitInvalidArgs, "INVALID_ARGS", fmt.Sprintf("local path %q is a directory", localPath), nil)
	}
	if info.Size() == 0 {
		return "", 0, cloudfs.ErrUploadNothing
	}
	if info.Size() > p115.UploadMaxTicketSize {
		return "", 0, cloudfs.ErrUploadTooLarge
	}
	name = strings.TrimSpace(remoteName)
	if name == "" {
		name = filepath.Base(localPath)
	}
	return name, info.Size(), nil
}

var fsUploadCmd = &cobra.Command{
	Use:   "upload <local-path>",
	Short: "Upload a local file (<=5 GiB) into a cloud directory",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		localPath := args[0]
		remoteName, size, err := validateLocalUploadFile(localPath, fsUploadTo, fsUploadName)
		if err != nil {
			return err
		}

		f, err := os.Open(localPath)
		if err != nil {
			return newCLIError(ExitInvalidArgs, "INVALID_ARGS", fmt.Sprintf("open local file: %v", err), err)
		}
		defer f.Close()

		ctx := context.Background()
		session, err := initFsSession(ctx, cmd)
		if err != nil {
			return err
		}
		entry, err := session.Upload(ctx, fsUploadTo, remoteName, size, f)
		if err != nil {
			return err
		}
		if globalJSON {
			writeJSONSuccess(cmd, toEntryJSON(entry))
			return nil
		}
		fmt.Fprintf(outWriter(), "uploaded: %s (%d bytes, id=%s)\n", entry.Name, entry.Size, entry.ID)
		return nil
	},
}

func init() {
	fsUploadCmd.Flags().StringVar(&fsUploadTo, "to", "", "target cloud directory path or id:<fid> (required)")
	fsUploadCmd.Flags().StringVar(&fsUploadName, "name", "", "remote filename (defaults to local basename)")
	fsCmd.AddCommand(fsUploadCmd)
}
