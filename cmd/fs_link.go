package cmd

import (
	"context"
	"fmt"
	"strings"

	"github.com/spf13/cobra"
	"github.com/zhifengle/rss2cloud/cloudfs"
)

var (
	fsLinkKind          string
	fsLinkIncludeCookie bool
)

func parseLinkKindFlag(raw string) (cloudfs.LinkKind, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", "download":
		return cloudfs.LinkKindDownload, nil
	case "video":
		return cloudfs.LinkKindVideo, nil
	case "image":
		return cloudfs.LinkKindImage, nil
	default:
		return "", newCLIError(ExitInvalidArgs, "INVALID_ARGS",
			fmt.Sprintf("invalid --kind %q: must be download|video|image", raw), nil)
	}
}

func sanitizeLinkResult(res cloudfs.LinkResult, includeCookie bool) map[string]any {
	headers := make(map[string]string)
	cookieIncluded := false
	for k, v := range res.Headers {
		if strings.EqualFold(k, "cookie") {
			if !includeCookie {
				continue
			}
			cookieIncluded = v != ""
		}
		headers[k] = v
	}
	data := map[string]any{
		"kind":            string(res.Kind),
		"url":             res.URL,
		"requires_cookie": res.RequiresCookie,
		"cookie_included": cookieIncluded,
	}
	if len(headers) > 0 {
		data["headers"] = headers
	}
	if res.FileName != "" {
		data["file_name"] = res.FileName
	}
	if res.FileSize > 0 {
		data["file_size"] = res.FileSize
	}
	if res.Duration > 0 {
		data["duration"] = res.Duration
	}
	if res.Width > 0 {
		data["width"] = res.Width
	}
	if res.Height > 0 {
		data["height"] = res.Height
	}
	return data
}

var fsLinkCmd = &cobra.Command{
	Use:   "link <target>",
	Short: "Get a download, video play, or image URL ticket (cookies masked by default; accepts path or id:<fid>)",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		kind, err := parseLinkKindFlag(fsLinkKind)
		if err != nil {
			return err
		}
		ctx := context.Background()
		session, err := initFsSession(ctx, cmd)
		if err != nil {
			return err
		}
		entry, res, err := session.GetLink(ctx, args[0], kind)
		if err != nil {
			return err
		}
		payload := sanitizeLinkResult(res, fsLinkIncludeCookie)
		payload["entry"] = toEntryJSON(entry)
		if globalJSON {
			writeJSONSuccess(cmd, payload)
			return nil
		}
		fmt.Fprintf(outWriter(), "url: %s\n", res.URL)
		if res.RequiresCookie && !fsLinkIncludeCookie {
			fmt.Fprintln(outWriter(), "note: cookie header omitted (pass --include-cookie to print it)")
		}
		return nil
	},
}

func init() {
	fsLinkCmd.Flags().StringVar(&fsLinkKind, "kind", "download", "link kind: download|video|image")
	fsLinkCmd.Flags().BoolVar(&fsLinkIncludeCookie, "include-cookie", false, "include plaintext Cookie header in output")
	fsCmd.AddCommand(fsLinkCmd)
}
