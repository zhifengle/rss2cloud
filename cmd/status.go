package cmd

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	"github.com/spf13/cobra"
	"github.com/zhifengle/rss2cloud/config"
)

var (
	statusLocal      bool
	statusShowConfig bool
)

var statusCmd = &cobra.Command{
	Use:   "status",
	Short: "Inspect local environment, database writability, optional masked config, and 115 auth/quota",
	Args:  cobra.NoArgs,
	RunE: func(cmd *cobra.Command, _ []string) error {
		cliParams := buildCLIParams(cmd)
		cfg, source, err := config.LoadWithOptions(cliParams, config.LoadAllOptions())
		if err != nil {
			return newCLIError(ExitInvalidArgs, "CONFIG_ERROR", err.Error(), err)
		}

		dbWritable, dbErr := checkDBWritable(cfg.Database.Path)
		cookieMeta := config.InspectCookieMetadata(cfg.Auth.Cookies)
		sanitizedProxy := config.SanitizeProxyURL(cfg.Proxy.HTTP)

		data := map[string]any{
			"config_source": map[string]any{
				"toml_path":         source.TOMLPath,
				"cookies_path":      source.CookiesPath,
				"toml_cookies_file": source.TOMLCookiesFile,
				"inline_cookies":    source.InlineCookies,
			},
			"database": map[string]any{
				"path":     cfg.Database.Path,
				"writable": dbWritable,
			},
			"proxy": map[string]any{
				"http": sanitizedProxy,
			},
			"rss_site_count": len(cfg.RSS),
			"cookie":         cookieMeta,
		}
		if dbErr != "" {
			data["database"].(map[string]any)["error"] = dbErr
		}

		var configData map[string]any
		if statusShowConfig {
			sites := make(map[string]any, len(cfg.Sites))
			for host, site := range cfg.Sites {
				sites[host] = map[string]any{
					"https_agent": site.HttpsAgent,
					"headers":     config.SanitizeHeaders(site.Headers),
				}
			}
			sanitizedRSS := make(map[string][]config.RssConfig, len(cfg.RSS))
			for host, items := range cfg.RSS {
				copied := make([]config.RssConfig, len(items))
				for i, item := range items {
					item.Url = config.SanitizeURL(item.Url)
					copied[i] = item
				}
				sanitizedRSS[host] = copied
			}
			configData = map[string]any{
				"sources": map[string]any{
					"toml_path":         source.TOMLPath,
					"cookies_path":      source.CookiesPath,
					"toml_cookies_file": source.TOMLCookiesFile,
					"inline_cookies":    source.InlineCookies,
				},
				"auth": map[string]any{
					"cookies": cookieMeta,
				},
				"server": map[string]any{
					"port": cfg.Server.Port,
				},
				"database": map[string]any{
					"path": cfg.Database.Path,
				},
				"p115": map[string]any{
					"disable_cache":   cfg.P115.DisableCache,
					"chunk_delay":     cfg.P115.ChunkDelay,
					"chunk_size":      cfg.P115.ChunkSize,
					"cooldown_min_ms": cfg.P115.CooldownMinMs,
					"cooldown_max_ms": cfg.P115.CooldownMaxMs,
				},
				"proxy": map[string]any{
					"http": sanitizedProxy,
				},
				"rss":   sanitizedRSS,
				"sites": sites,
			}
			data["config"] = configData
		}

		if !statusLocal {
			if _, err := initAgent(cmd); err != nil {
				return err
			}
			quota, err := pAgent.GetQuota()
			if err != nil {
				return err
			}
			data["auth"] = map[string]any{
				"authenticated":  true,
				"user_id_masked": quota.UserIDMasked,
				"user_name":      quota.UserName,
				"is_vip":         quota.IsVIP,
			}
			data["quota"] = quota
		}

		if globalJSON {
			writeJSONSuccess(cmd, data)
			return nil
		}
		fmt.Fprintf(outWriter(), "config: %s\n", fallbackString(source.TOMLPath, "(auto/legacy)"))
		fmt.Fprintf(outWriter(), "db:     %s (writable=%v)\n", cfg.Database.Path, dbWritable)
		fmt.Fprintf(outWriter(), "proxy:  %s\n", fallbackString(sanitizedProxy, "(none)"))
		fmt.Fprintf(outWriter(), "cookie: present=%v keys=%v user=%s\n", cookieMeta.Present, cookieMeta.Keys, cookieMeta.UserIDMasked)
		if quotaAny, ok := data["quota"]; ok {
			// Print concise auth and storage quota summary.
			raw, _ := json.Marshal(quotaAny)
			var qMap map[string]any
			_ = json.Unmarshal(raw, &qMap)
			fmt.Fprintf(outWriter(), "auth:   ok user=%v (%v) vip=%v\n", qMap["user_name"], qMap["user_id_masked"], qMap["is_vip"])
			fmt.Fprintf(outWriter(), "quota:  used=%v / total=%v (avail=%v)\n", qMap["used_format"], qMap["total_format"], qMap["remaining_format"])
		}
		if statusShowConfig && configData != nil {
			raw, _ := json.MarshalIndent(configData, "", "  ")
			_, _ = outWriter().Write(append(raw, '\n'))
		}
		return nil
	},
}

func checkDBWritable(dbPath string) (bool, string) {
	if dbPath == "" {
		dbPath = "db.sqlite"
	}
	if info, err := os.Stat(dbPath); err == nil {
		if info.IsDir() {
			return false, "database path is a directory"
		}
		f, openErr := os.OpenFile(dbPath, os.O_RDWR, 0)
		if openErr != nil {
			return false, openErr.Error()
		}
		_ = f.Close()
		return true, ""
	} else if !os.IsNotExist(err) {
		return false, err.Error()
	}
	ancestor := filepath.Dir(dbPath)
	if ancestor == "" {
		ancestor = "."
	}
	for {
		info, statErr := os.Stat(ancestor)
		if statErr == nil {
			if !info.IsDir() {
				return false, fmt.Sprintf("database parent is not a directory: %s", ancestor)
			}
			break
		}
		if !os.IsNotExist(statErr) {
			return false, statErr.Error()
		}
		parent := filepath.Dir(ancestor)
		if parent == ancestor {
			return false, fmt.Sprintf("no existing parent directory for %s", dbPath)
		}
		ancestor = parent
	}
	tmp, err := os.CreateTemp(ancestor, ".rss2cloud-probe-*")
	if err != nil {
		return false, err.Error()
	}
	name := tmp.Name()
	_ = tmp.Close()
	_ = os.Remove(name)
	return true, ""
}

func fallbackString(s, fallback string) string {
	if s == "" {
		return fallback
	}
	return s
}

func init() {
	statusCmd.Flags().BoolVar(&statusLocal, "local", false, "skip live 115 auth and quota check")
	statusCmd.Flags().BoolVar(&statusShowConfig, "show-config", false, "include full masked effective configuration")
	rootCmd.AddCommand(statusCmd)
}
