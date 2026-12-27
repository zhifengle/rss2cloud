package cmd

import (
	"fmt"
	"os"
	"sort"

	"github.com/spf13/cobra"
	"github.com/zhifengle/rss2cloud/config"
	"github.com/zhifengle/rss2cloud/p115"
	"github.com/zhifengle/rss2cloud/request"
	"github.com/zhifengle/rss2cloud/rsssite"
	"github.com/zhifengle/rss2cloud/store"
)

var (
	rssListSite   string
	rssTargetName string
	rssTargetAll  bool
	rssRunDryRun  bool

	rssCmd = &cobra.Command{
		Use:   "rss",
		Short: "Inspect, preview, and run RSS subscriptions",
	}

	rssListCmd = &cobra.Command{
		Use:   "list",
		Short: "List configured RSS feeds",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			cfg, _, err := config.LoadWithOptions(buildCLIParams(cmd), config.LoadOptions{RSS: true})
			if err != nil {
				return newCLIError(ExitInvalidArgs, "CONFIG_ERROR", err.Error(), err)
			}
			hosts := make([]string, 0, len(cfg.RSS))
			for h := range cfg.RSS {
				if rssListSite != "" && h != rssListSite {
					continue
				}
				hosts = append(hosts, h)
			}
			sort.Strings(hosts)

			type feedItem struct {
				Site       string `json:"site"`
				Name       string `json:"name"`
				URL        string `json:"url"`
				CID        string `json:"cid,omitempty"`
				SavePath   string `json:"savepath,omitempty"`
				Filter     string `json:"filter,omitempty"`
				Exclude    string `json:"exclude,omitempty"`
				Expiration uint   `json:"expiration,omitempty"`
			}
			items := make([]feedItem, 0)
			for _, h := range hosts {
				for _, f := range cfg.RSS[h] {
					items = append(items, feedItem{
						Site:       h,
						Name:       f.Name,
						URL:        f.Url,
						CID:        f.Cid,
						SavePath:   f.SavePath,
						Filter:     f.Filter,
						Exclude:    f.Exclude,
						Expiration: f.Expiration,
					})
				}
			}
			if globalJSON {
				writeJSONSuccess(cmd, map[string]any{
					"count": len(items),
					"items": items,
				})
				return nil
			}
			if len(items) == 0 {
				fmt.Fprintln(outWriter(), "no rss feeds configured")
				return nil
			}
			for _, it := range items {
				fmt.Fprintf(outWriter(), "[%s] %s  %s\n", it.Site, it.Name, it.URL)
			}
			return nil
		},
	}

	rssPreviewCmd = &cobra.Command{
		Use:   "preview [url]",
		Short: "Fetch, filter, and check local dedup for RSS feeds without submitting to 115",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, _, err := config.LoadWithOptions(buildCLIParams(cmd), config.LoadOptions{RSS: true, Sites: true})
			if err != nil {
				return newCLIError(ExitInvalidArgs, "CONFIG_ERROR", err.Error(), err)
			}
			request.ApplyConfig(cfg)
			rsssite.SetConfigPath(globalConfigPath)
			if rssJsonPath != "" {
				rsssite.SetRssJsonPath(rssJsonPath)
			}
			feeds, err := selectRSSFeeds(cfg, args, rssTargetName, rssTargetAll)
			if err != nil {
				return err
			}

			var st *store.Store
			if !cfg.P115.DisableCache {
				if _, statErr := os.Stat(cfg.Database.Path); statErr == nil {
					opened, openErr := store.NewWithPath(cfg.Database.Path)
					if openErr != nil {
						return newCLIError(ExitGeneralError, "PROVIDER_FAILURE", fmt.Sprintf("open database %s: %v", cfg.Database.Path, openErr), openErr)
					}
					st = opened
					defer st.Close()
				} else if !os.IsNotExist(statErr) {
					return newCLIError(ExitGeneralError, "PROVIDER_FAILURE", fmt.Sprintf("open database %s: %v", cfg.Database.Path, statErr), statErr)
				}
			}

			previews := make([]p115.FeedPreview, 0, len(feeds))
			var firstErr error
			failed := 0
			for _, f := range feeds {
				fc := f
				prev, prevErr := p115.PreviewRssFeed(&fc, st, cfg.P115.DisableCache)
				previews = append(previews, prev)
				if prevErr != nil {
					failed++
					if firstErr == nil {
						firstErr = prevErr
					}
				}
			}
			if firstErr != nil {
				return withPartialDetails(firstErr, map[string]any{
					"feeds":        previews,
					"total_feeds":  len(previews),
					"failed_feeds": failed,
				})
			}
			if globalJSON {
				writeJSONSuccess(cmd, map[string]any{
					"total_feeds":  len(previews),
					"failed_feeds": failed,
					"feeds":        previews,
				})
				return nil
			}
			for _, p := range previews {
				fmt.Fprintf(outWriter(), "[%s] fetched=%d matched=%d filtered=%d skipped_cached=%d pending=%d\n",
					p.Name, p.Fetched, p.Matched, p.Filtered, p.SkippedCached, p.PendingCount)
			}
			return nil
		},
	}

	rssRunCmd = &cobra.Command{
		Use:   "run [url]",
		Short: "Execute RSS feeds and submit offline tasks to 115",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := initAgent(cmd)
			if err != nil {
				return err
			}
			fullCfg, _, cfgErr := config.LoadWithOptions(buildCLIParams(cmd), config.LoadOptions{RSS: true})
			if cfgErr != nil {
				return newCLIError(ExitInvalidArgs, "CONFIG_ERROR", cfgErr.Error(), cfgErr)
			}
			fullCfg.P115 = cfg.P115
			feeds, err := selectRSSFeeds(fullCfg, args, rssTargetName, rssTargetAll)
			if err != nil {
				return err
			}
			res, runErr := pAgent.RunRssFeeds(feeds, rssRunDryRun)
			if runErr != nil {
				return withPartialDetails(runErr, map[string]any{
					"dry_run":      rssRunDryRun,
					"feeds":        res.Feeds,
					"total_feeds":  res.TotalFeeds,
					"failed_feeds": res.FailedFeeds,
				})
			}
			if globalJSON {
				writeJSONSuccess(cmd, map[string]any{
					"dry_run":      rssRunDryRun,
					"total_feeds":  res.TotalFeeds,
					"failed_feeds": res.FailedFeeds,
					"feeds":        res.Feeds,
				})
				return nil
			}
			for _, f := range res.Feeds {
				fmt.Fprintf(outWriter(), "[%s] fetched=%d filtered=%d skipped=%d submitted=%d rejected=%d\n",
					f.Name, f.Fetched, f.Filtered, f.SkippedCached, f.Submitted, f.Rejected)
			}
			return nil
		},
	}
)

func selectRSSFeeds(cfg *config.Config, args []string, name string, all bool) ([]rsssite.RssConfig, error) {
	if len(args) > 0 && args[0] != "" {
		url := args[0]
		for _, list := range cfg.RSS {
			for _, f := range list {
				if rsssite.IsSameRSSURL(f.Url, url) {
					return []rsssite.RssConfig{{
						Name: f.Name, Url: f.Url, Cid: f.Cid, SavePath: f.SavePath,
						Filter: f.Filter, Exclude: f.Exclude, Expiration: f.Expiration,
					}}, nil
				}
			}
		}
		return []rsssite.RssConfig{{Url: url}}, nil
	}
	if name != "" {
		var matched []rsssite.RssConfig
		for _, list := range cfg.RSS {
			for _, f := range list {
				if f.Name == name {
					matched = append(matched, rsssite.RssConfig{
						Name: f.Name, Url: f.Url, Cid: f.Cid, SavePath: f.SavePath,
						Filter: f.Filter, Exclude: f.Exclude, Expiration: f.Expiration,
					})
				}
			}
		}
		if len(matched) == 0 {
			return nil, newCLIError(ExitConflict, "NOT_FOUND", fmt.Sprintf("rss feed named %q not found", name), nil)
		}
		return matched, nil
	}

	_ = all
	hosts := make([]string, 0, len(cfg.RSS))
	for h := range cfg.RSS {
		hosts = append(hosts, h)
	}
	sort.Strings(hosts)
	var out []rsssite.RssConfig
	for _, h := range hosts {
		for _, f := range cfg.RSS[h] {
			out = append(out, rsssite.RssConfig{
				Name: f.Name, Url: f.Url, Cid: f.Cid, SavePath: f.SavePath,
				Filter: f.Filter, Exclude: f.Exclude, Expiration: f.Expiration,
			})
		}
	}
	return out, nil
}

func init() {
	rssListCmd.Flags().StringVar(&rssListSite, "site", "", "filter by site host")
	rssPreviewCmd.Flags().StringVar(&rssTargetName, "name", "", "select feed by configured name")
	rssPreviewCmd.Flags().BoolVar(&rssTargetAll, "all", false, "preview all configured feeds")
	rssRunCmd.Flags().StringVar(&rssTargetName, "name", "", "select feed by configured name")
	rssRunCmd.Flags().BoolVar(&rssTargetAll, "all", false, "run all configured feeds")
	rssRunCmd.Flags().BoolVar(&rssRunDryRun, "dry-run", false, "validate and preview without submitting to 115")

	rssCmd.AddCommand(rssListCmd, rssPreviewCmd, rssRunCmd)
	rootCmd.AddCommand(rssCmd)
}
