package cmd

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/spf13/cobra"
	"github.com/zhifengle/rss2cloud/config"
)

var doctorCheckAuth bool

var doctorCmd = &cobra.Command{
	Use:   "doctor",
	Short: "Inspect configuration, database writability, proxy, and optional 115 auth health",
	Args:  cobra.NoArgs,
	RunE: func(cmd *cobra.Command, _ []string) error {
		cliParams := buildCLIParams(cmd)
		cfg, source, err := config.LoadWithOptions(cliParams, config.LoadAllOptions())
		if err != nil {
			return newCLIError(ExitInvalidArgs, "CONFIG_ERROR", err.Error(), err)
		}

		dbWritable, dbErr := checkDBWritable(cfg.Database.Path)
		cookieMeta := config.InspectCookieMetadata(cfg.Auth.Cookies)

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
				"http": cfg.Proxy.HTTP,
			},
			"rss_site_count": len(cfg.RSS),
			"cookie":         cookieMeta,
		}
		if dbErr != "" {
			data["database"].(map[string]any)["error"] = dbErr
		}

		if doctorCheckAuth {
			if _, err := initAgent(cmd); err != nil {
				return err
			}
			quota, err := pAgent.GetQuota()
			if err != nil {
				return err
			}
			data["auth_check"] = map[string]any{
				"ok":    true,
				"quota": quota,
			}
		}

		if globalJSON {
			writeJSONSuccess(cmd, data)
			return nil
		}
		fmt.Fprintf(outWriter(), "config: %s\n", fallbackString(source.TOMLPath, "(auto/legacy)"))
		fmt.Fprintf(outWriter(), "db:     %s (writable=%v)\n", cfg.Database.Path, dbWritable)
		fmt.Fprintf(outWriter(), "proxy:  %s\n", fallbackString(cfg.Proxy.HTTP, "(none)"))
		fmt.Fprintf(outWriter(), "cookie: present=%v keys=%v user=%s\n", cookieMeta.Present, cookieMeta.Keys, cookieMeta.UserIDMasked)
		if doctorCheckAuth {
			fmt.Fprintln(outWriter(), "auth:   ok")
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
	doctorCmd.Flags().BoolVar(&doctorCheckAuth, "check-auth", false, "verify 115 login state and quota against upstream API")
	rootCmd.AddCommand(doctorCmd)
}
