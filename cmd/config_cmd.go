package cmd

import (
	"encoding/json"

	"github.com/spf13/cobra"
	"github.com/zhifengle/rss2cloud/config"
)

var (
	configCmd = &cobra.Command{
		Use:   "config",
		Short: "Inspect effective configuration",
	}

	configShowCmd = &cobra.Command{
		Use:   "show",
		Short: "Show effective merged configuration with secrets masked",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			cliParams := buildCLIParams(cmd)
			cfg, source, err := config.LoadWithOptions(cliParams, config.LoadAllOptions())
			if err != nil {
				return newCLIError(ExitInvalidArgs, "CONFIG_ERROR", err.Error(), err)
			}

			sites := make(map[string]any, len(cfg.Sites))
			for host, site := range cfg.Sites {
				sites[host] = map[string]any{
					"https_agent": site.HttpsAgent,
					"headers":     config.SanitizeHeaders(site.Headers),
				}
			}

			data := map[string]any{
				"sources": map[string]any{
					"toml_path":         source.TOMLPath,
					"cookies_path":      source.CookiesPath,
					"toml_cookies_file": source.TOMLCookiesFile,
					"inline_cookies":    source.InlineCookies,
				},
				"auth": map[string]any{
					"cookies": config.InspectCookieMetadata(cfg.Auth.Cookies),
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
					"http": cfg.Proxy.HTTP,
				},
				"rss":   cfg.RSS,
				"sites": sites,
			}

			if globalJSON {
				writeJSONSuccess(cmd, data)
				return nil
			}
			raw, _ := json.MarshalIndent(data, "", "  ")
			_, _ = outWriter().Write(append(raw, '\n'))
			return nil
		},
	}
)

func init() {
	configCmd.AddCommand(configShowCmd)
	rootCmd.AddCommand(configCmd)
}
