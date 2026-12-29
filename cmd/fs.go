package cmd

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/spf13/cobra"
	"github.com/zhifengle/rss2cloud/cloudfs"
	"github.com/zhifengle/rss2cloud/config"
	"github.com/zhifengle/rss2cloud/p115"
	"github.com/zhifengle/rss2cloud/request"
	"github.com/zhifengle/rss2cloud/rsssite"
	"github.com/zhifengle/rss2cloud/store"
)

// fs-level shared flags
var (
	fsCwd      string
	fsRootID   string
	fsCacheTTL time.Duration
)

var fsCmd = &cobra.Command{
	Use:   "fs",
	Short: "Cloud filesystem operations (targets accept paths or id:<fid>)",
	Args:  cobra.NoArgs,
	RunE: func(cmd *cobra.Command, _ []string) error {
		return cmd.Help()
	},
}

func init() {
	fsCmd.PersistentFlags().StringVar(&fsCwd, "cwd", "", "starting working directory (default /)")
	fsCmd.PersistentFlags().StringVar(&fsRootID, "root-id", "", "override provider logical root ID")
	fsCmd.PersistentFlags().DurationVar(&fsCacheTTL, "cache-ttl", cloudfs.DefaultListCacheTTL, "directory listing cache TTL across memory and SQLite (0 disables)")

	fsCmd.AddCommand(fsLsCmd)
	fsCmd.AddCommand(fsStatCmd)
	fsCmd.AddCommand(fsMkdirCmd)
	fsCmd.AddCommand(fsRenameCmd)
	fsCmd.AddCommand(fsMvCmd)
	fsCmd.AddCommand(fsRmCmd)
	fsCmd.AddCommand(fsCpCmd)
	fsCmd.AddCommand(fsFlattenCmd)

	rootCmd.AddCommand(fsCmd)
}

type sqliteDirCacheAdapter struct {
	st *store.Store
}

func (a *sqliteDirCacheAdapter) GetDir(scope, dirID string) (cloudfs.CachedDirListing, bool) {
	if a == nil || a.st == nil {
		return cloudfs.CachedDirListing{}, false
	}
	row, ok, err := a.st.GetDirCache(scope, dirID)
	if err != nil || !ok {
		return cloudfs.CachedDirListing{}, false
	}
	var entries []cloudfs.Entry
	if err := json.Unmarshal(row.EntriesJSON, &entries); err != nil {
		return cloudfs.CachedDirListing{}, false
	}
	return cloudfs.CachedDirListing{
		Entries:   entries,
		UpdatedAt: row.UpdatedAt,
		ExpiresAt: row.ExpiresAt,
	}, true
}

func (a *sqliteDirCacheAdapter) SetDir(scope, dirID string, entries []cloudfs.Entry, ttl time.Duration) {
	if a == nil || a.st == nil {
		return
	}
	raw, err := json.Marshal(entries)
	if err != nil {
		return
	}
	_ = a.st.SetDirCache(scope, dirID, raw, ttl)
}

func (a *sqliteDirCacheAdapter) InvalidateDirs(scope string, dirIDs ...string) {
	if a == nil || a.st == nil {
		return
	}
	_ = a.st.DeleteDirCache(scope, dirIDs...)
}

func (a *sqliteDirCacheAdapter) ClearScope(scope string) {
	if a == nil || a.st == nil {
		return
	}
	_ = a.st.ClearDirCache(scope)
}

func (a *sqliteDirCacheAdapter) FindEntryByID(scope, entryID string, maxAge time.Duration) (cloudfs.Entry, bool) {
	if a == nil || a.st == nil || maxAge <= 0 {
		return cloudfs.Entry{}, false
	}
	blobs, err := a.st.ListValidDirCache(scope, maxAge)
	if err != nil {
		return cloudfs.Entry{}, false
	}
	for _, raw := range blobs {
		var entries []cloudfs.Entry
		if err := json.Unmarshal(raw, &entries); err != nil {
			continue
		}
		for _, e := range entries {
			if e.ID == entryID {
				return e, true
			}
		}
	}
	return cloudfs.Entry{}, false
}

// initFsSession initialises a p115.Agent and returns a cloudfs.Session.
func initFsSession(ctx context.Context, cmd *cobra.Command) (*cloudfs.Session, error) {
	cliParams := buildCLIParams(cmd)
	cfg, source, err := config.LoadWithOptions(cliParams, config.LoadOptions{Auth: true, Sites: true})
	if err != nil {
		return nil, newCLIError(ExitInvalidArgs, "CONFIG_ERROR", fmt.Sprintf("load config: %v", err), err)
	}

	request.ApplyConfig(cfg)
	rsssite.SetConfigPath(globalConfigPath)
	p115.SetOption(p115.Option{
		DisableCache:  cfg.P115.DisableCache,
		ChunkDelay:    cfg.P115.ChunkDelay,
		ChunkSize:     cfg.P115.ChunkSize,
		CooldownMinMs: cfg.P115.CooldownMinMs,
		CooldownMaxMs: cfg.P115.CooldownMaxMs,
		DatabasePath:  cfg.Database.Path,
		ConfigPath:    globalConfigPath,
		CookiesPath:   source.CookiesPath,
	})

	var agent *p115.Agent
	if qrLogin {
		if cfg.Auth.Cookies != "" {
			agent, err = p115.NewAgent(cfg.Auth.Cookies)
			if err != nil {
				if isNonInteractive(cmd) {
					return nil, newCLIError(ExitInvalidArgs, "NON_INTERACTIVE_UNSUPPORTED", "qrcode login is disabled in non-interactive mode", err)
				}
				agent, err = p115.QrcodeLogin()
			}
		} else {
			if isNonInteractive(cmd) {
				return nil, newCLIError(ExitInvalidArgs, "NON_INTERACTIVE_UNSUPPORTED", "qrcode login is disabled in non-interactive mode", nil)
			}
			agent, err = p115.QrcodeLogin()
		}
	} else if cfg.Auth.Cookies != "" {
		agent, err = p115.NewAgent(cfg.Auth.Cookies)
	} else {
		agent, err = p115.New()
	}
	if err != nil {
		return nil, err
	}

	driver := agent.FileSystemWithOption(p115.FileSystemOption{
		RootID: fsRootID,
	})

	session, err := cloudfs.NewSession(ctx, driver)
	if err != nil {
		return nil, err
	}

	effectiveTTL := fsCacheTTL
	if cfg.P115.DisableCache || disableCache {
		effectiveTTL = 0
	}
	configureSessionListCacheTTL(session, effectiveTTL)
	if effectiveTTL > 0 && agent.StoreInstance != nil {
		session.SetDirCacheStore(&sqliteDirCacheAdapter{st: agent.StoreInstance}, agent.CacheScope(fsRootID))
	}

	if fsCwd != "" {
		if _, err := session.Cd(ctx, fsCwd); err != nil {
			return nil, fmt.Errorf("--cwd %q: %w", fsCwd, err)
		}
	}
	return session, nil
}

func configureSessionListCacheTTL(session *cloudfs.Session, ttl time.Duration) {
	if session == nil {
		return
	}
	session.SetListCacheTTL(ttl)
}
