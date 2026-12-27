package cmd

import (
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"

	"github.com/spf13/cobra"
	"github.com/zhifengle/rss2cloud/config"
	"github.com/zhifengle/rss2cloud/p115"
	"github.com/zhifengle/rss2cloud/request"
)

var (
	authImportStdin  bool
	authImportVerify bool

	authCmd = &cobra.Command{
		Use:   "auth",
		Short: "Inspect, login, or import 115 authentication state",
	}

	authStatusCmd = &cobra.Command{
		Use:   "status",
		Short: "Check current 115 authentication status",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if _, err := initAgent(cmd); err != nil {
				return err
			}
			user, err := pAgent.GetUserInfo()
			if err != nil {
				return err
			}
			data := map[string]any{
				"authenticated":  true,
				"user_id_masked": config.MaskValue(strconv.Itoa(user.Id)),
				"user_name":      user.Name,
				"is_vip":         user.IsVip,
			}
			if globalJSON {
				writeJSONSuccess(cmd, data)
				return nil
			}
			fmt.Fprintf(outWriter(), "authenticated: true user=%s (%s) vip=%v\n", user.Name, data["user_id_masked"], user.IsVip)
			return nil
		},
	}

	authLoginCmd = &cobra.Command{
		Use:   "login",
		Short: "Login to 115 by scanning a QR code and persist cookies",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if isNonInteractive(cmd) {
				return newCLIError(ExitInvalidArgs, "NON_INTERACTIVE_UNSUPPORTED", "auth login requires an interactive terminal", nil)
			}
			cliParams := buildCLIParams(cmd)
			cfg, source, err := config.LoadWithOptions(cliParams, config.LoadOptions{Auth: true, Sites: true})
			if err != nil {
				return newCLIError(ExitInvalidArgs, "CONFIG_ERROR", err.Error(), err)
			}
			targetPath, hasInline, _, targetErr := config.ResolveCookieTarget(globalConfigPath)
			if targetErr != nil {
				return newCLIError(ExitInvalidArgs, "CONFIG_ERROR", targetErr.Error(), targetErr)
			}
			if hasInline {
				return newCLIError(ExitInvalidArgs, "CONFIG_ERROR", "config.toml contains inline auth.cookies which overrides cookies_file; migrate to auth.cookies_file first", nil)
			}
			request.ApplyConfig(cfg)
			p115.SetOption(p115.Option{
				DisableCache:  cfg.P115.DisableCache,
				ChunkDelay:    cfg.P115.ChunkDelay,
				ChunkSize:     cfg.P115.ChunkSize,
				CooldownMinMs: cfg.P115.CooldownMinMs,
				CooldownMaxMs: cfg.P115.CooldownMaxMs,
				DatabasePath:  cfg.Database.Path,
				ConfigPath:    globalConfigPath,
				CookiesPath:   fallbackString(source.CookiesPath, targetPath),
			})
			ag, err := p115.QrcodeLogin()
			if err != nil {
				return err
			}
			user, err := ag.GetUserInfo()
			if err != nil {
				return err
			}
			data := map[string]any{
				"login":          true,
				"user_id_masked": config.MaskValue(strconv.Itoa(user.Id)),
				"user_name":      user.Name,
				"target_file":    targetPath,
			}
			if globalJSON {
				writeJSONSuccess(cmd, data)
				return nil
			}
			fmt.Fprintf(outWriter(), "login successful: %s (%s) saved to %s\n", user.Name, data["user_id_masked"], targetPath)
			return nil
		},
	}

	authImportCmd = &cobra.Command{
		Use:   "import",
		Short: "Import 115 cookies from stdin atomically without echoing plaintext",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if !authImportStdin {
				return newCLIError(ExitInvalidArgs, "INVALID_ARGS", "auth import requires --stdin", nil)
			}
			targetPath, hasInline, _, err := config.ResolveCookieTarget(globalConfigPath)
			if err != nil {
				return newCLIError(ExitInvalidArgs, "CONFIG_ERROR", err.Error(), err)
			}
			if hasInline && isNonInteractive(cmd) {
				return newCLIError(ExitInvalidArgs, "CONFIG_ERROR", "config.toml contains inline auth.cookies which overrides cookies_file; remove inline auth.cookies and use auth.cookies_file", nil)
			}

			rawBytes, err := io.ReadAll(inReader())
			if err != nil {
				return newCLIError(ExitInvalidArgs, "INVALID_ARGS", fmt.Sprintf("read stdin: %v", err), err)
			}
			cookieStr := strings.TrimSpace(string(rawBytes))
			meta := config.InspectCookieMetadata(cookieStr)
			if !meta.Present || len(meta.Missing) > 0 {
				return newCLIError(ExitInvalidArgs, "INVALID_ARGS", fmt.Sprintf("cookie missing required field(s): %s", strings.Join(meta.Missing, ", ")), nil)
			}

			verified := false
			if authImportVerify {
				cliParams := buildCLIParams(cmd)
				cfg, _, cfgErr := config.LoadWithOptions(cliParams, config.LoadOptions{Sites: true})
				if cfgErr != nil {
					return newCLIError(ExitInvalidArgs, "CONFIG_ERROR", cfgErr.Error(), cfgErr)
				}
				request.ApplyConfig(cfg)
				p115.SetOption(p115.Option{
					CooldownMinMs: cfg.P115.CooldownMinMs,
					CooldownMaxMs: cfg.P115.CooldownMaxMs,
					DatabasePath:  cfg.Database.Path,
					ConfigPath:    globalConfigPath,
					CookiesPath:   targetPath,
				})
				ag, agentErr := p115.NewAgent(cookieStr)
				if agentErr != nil {
					return agentErr
				}
				if _, userErr := ag.GetUserInfo(); userErr != nil {
					return userErr
				}
				verified = true
			}

			if err := config.WriteCookiesFileAtomic(targetPath, cookieStr); err != nil {
				return newCLIError(ExitGeneralError, "PROVIDER_FAILURE", fmt.Sprintf("write cookies file: %v", err), err)
			}

			data := map[string]any{
				"keys":           meta.Keys,
				"client_tag":     meta.ClientTag,
				"user_id_masked": meta.UserIDMasked,
				"length":         meta.Length,
				"target_file":    targetPath,
				"verified":       verified,
			}
			if globalJSON {
				writeJSONSuccess(cmd, data)
				return nil
			}
			fmt.Fprintf(outWriter(), "imported cookies: keys=%v user=%s target=%s verified=%v\n", meta.Keys, meta.UserIDMasked, targetPath, verified)
			return nil
		},
	}
)

var activeIn io.Reader = os.Stdin

func inReader() io.Reader {
	if activeIn != nil {
		return activeIn
	}
	return os.Stdin
}

func init() {
	authImportCmd.Flags().BoolVar(&authImportStdin, "stdin", false, "read Cookie header from stdin")
	authImportCmd.Flags().BoolVar(&authImportVerify, "verify", false, "verify cookies against 115 before writing")
	authCmd.AddCommand(authStatusCmd, authLoginCmd, authImportCmd)
	rootCmd.AddCommand(authCmd)
}
