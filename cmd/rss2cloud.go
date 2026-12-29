package cmd

import (
	"bufio"
	"fmt"
	"io"
	"log"
	"os"
	"strings"

	"github.com/spf13/cobra"
	"github.com/zhifengle/rss2cloud/cloudfs"
	"github.com/zhifengle/rss2cloud/config"
	"github.com/zhifengle/rss2cloud/p115"
	"github.com/zhifengle/rss2cloud/request"
	"github.com/zhifengle/rss2cloud/rsssite"
	"github.com/zhifengle/rss2cloud/server"
)

var (
	pAgent        *p115.Agent
	rssUrl        string
	cookies       string
	rssJsonPath   string
	qrLogin       bool
	disableCache  bool
	chunkDelay    int
	chunkSize     int
	cooldownMinMs int
	cooldownMaxMs int
	clearTaskNum  int
	rootCmd       = &cobra.Command{
		Use:           "rss2cloud",
		Short:         `Add offline tasks to 115`,
		SilenceErrors: true,
		SilenceUsage:  true,
		PersistentPreRun: func(_cmd *cobra.Command, _args []string) {
			if globalQuiet {
				log.SetOutput(io.Discard)
			} else {
				log.SetOutput(errWriter())
			}
		},
		RunE: func(cmd *cobra.Command, _args []string) error {
			clearTaskRequested := cmd.Flags().Changed("clear-task-type") || clearTaskNum != 0
			if clearTaskRequested {
				if clearTaskNum < 1 || clearTaskNum > 6 {
					return newCLIError(ExitInvalidArgs, "INVALID_ARGS", fmt.Sprintf("invalid --clear-task-type %d: must be 1-6", clearTaskNum), nil)
				}
				if (clearTaskNum == 5 || clearTaskNum == 6) && isNonInteractive(cmd) {
					return newCLIError(ExitInvalidArgs, "CONFIRMATION_REQUIRED", "deprecated --clear-task-type 5/6 deletes files; use 'rss2cloud task clear --type done-and-delete|all-and-delete --yes'", nil)
				}
			}
			if _, err := initAgent(cmd); err != nil {
				return err
			}
			rsssite.SetConfigPath(globalConfigPath)
			if rssJsonPath != "" {
				rsssite.SetRssJsonPath(rssJsonPath)
			}
			if rssUrl != "" {
				res, err := pAgent.AddRssUrlTaskWithResult(rssUrl)
				if err != nil {
					return withPartialDetails(err, map[string]any{"feeds": res.Feeds, "total_feeds": res.TotalFeeds, "failed_feeds": res.FailedFeeds})
				}
				if globalJSON {
					writeJSONSuccess(cmd, res)
				}
				return nil
			}
			if clearTaskRequested {
				if err := pAgent.OfflineClear(clearTaskNum - 1); err != nil {
					return err
				}
				if globalJSON {
					writeJSONSuccess(cmd, map[string]any{"cleared_type": clearTaskNum})
				}
				return nil
			}
			if qrLogin {
				// -q without other actions: just login and save cookies
				if globalJSON {
					writeJSONSuccess(cmd, map[string]any{"login": true})
				} else {
					log.Println("login successful")
				}
				return nil
			}
			res, err := pAgent.ExecuteAllRssTaskWithResult()
			if err != nil {
				return withPartialDetails(err, map[string]any{"feeds": res.Feeds, "total_feeds": res.TotalFeeds, "failed_feeds": res.FailedFeeds})
			}
			if globalJSON {
				writeJSONSuccess(cmd, res)
			}
			return nil
		},
	}
	// magnet link
	linkUrl       string
	cid           string
	magnetDir     string
	savepath      string
	textFile      string
	magnetStdin   bool
	magnetDryRun  bool
	magnetCmd     = &cobra.Command{
		Use:   "magnet [link...]",
		Short: `Add magnet tasks to 115`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if cid != "" && magnetDir != "" {
				return newCLIError(ExitInvalidArgs, "INVALID_ARGS", "--cid and --dir are mutually exclusive", nil)
			}
			magnets := make([]string, 0, len(args))
			for _, a := range args {
				if t := strings.TrimSpace(a); t != "" {
					magnets = append(magnets, t)
				}
			}
			if textFile != "" {
				fromFile, err := rsssite.GetMagnetsFromText(textFile)
				if err != nil {
					return newCLIError(ExitInvalidArgs, "CONFIG_ERROR", err.Error(), err)
				}
				magnets = append(magnets, fromFile...)
			}
			if linkUrl != "" {
				if t := strings.TrimSpace(linkUrl); t != "" {
					magnets = append(magnets, t)
				}
			}
			if magnetStdin {
				scanner := bufio.NewScanner(inReader())
				scanner.Buffer(make([]byte, 64*1024), 1024*1024)
				for scanner.Scan() {
					if line := strings.TrimSpace(scanner.Text()); line != "" {
						magnets = append(magnets, line)
					}
				}
				if err := scanner.Err(); err != nil {
					return newCLIError(ExitInvalidArgs, "INVALID_ARGS", fmt.Sprintf("read stdin: %v", err), err)
				}
			}
			if len(magnets) == 0 {
				return newCLIError(ExitInvalidArgs, "INVALID_ARGS", "magnets is empty", nil)
			}

			targetCID := cid
			if magnetDir != "" {
				ctx := cmd.Context()
				session, err := initFsSession(ctx, cmd)
				if err != nil {
					return err
				}
				entry, _, err := session.Resolve(ctx, magnetDir)
				if err != nil {
					return err
				}
				if !entry.IsDir() {
					return cloudfs.ErrNotDirectory
				}
				targetCID = entry.ID
			}

			if magnetDryRun {
				data := map[string]any{
					"dry_run":    true,
					"requested":  len(magnets),
					"links":      magnets,
					"target_cid": targetCID,
					"savepath":   savepath,
				}
				if globalJSON {
					writeJSONSuccess(cmd, data)
				} else {
					fmt.Fprintf(outWriter(), "dry-run: %d magnet task(s) target_cid=%s savepath=%s\n", len(magnets), targetCID, savepath)
				}
				return nil
			}

			if _, err := initAgent(cmd); err != nil {
				return err
			}
			res, err := pAgent.AddMagnetTaskWithResult(magnets, targetCID, savepath)
			if err != nil {
				return withPartialDetails(err, map[string]any{
					"requested": res.Requested,
					"submitted": res.Submitted,
					"rejected":  res.Rejected,
					"hashes":    res.Hashes,
				})
			}
			if globalJSON {
				writeJSONSuccess(cmd, res)
			} else {
				fmt.Fprintf(outWriter(), "submitted %d/%d magnet task(s)\n", res.Submitted, res.Requested)
			}
			return nil
		},
	}
	// server subcommand
	port int

	serverCmd = &cobra.Command{
		Use:   "server",
		Short: `Start server`,
		RunE: func(cmd *cobra.Command, _args []string) error {
			cfg, err := initAgent(cmd)
			if err != nil {
				return err
			}
			server.New(pAgent, cfg.Server.Port).StartServer()
			return nil
		},
	}
)

func Execute() {
	if code := executeWith(os.Args[1:], os.Stdout, os.Stderr); code != ExitOK {
		os.Exit(code)
	}
}

func init() {
	rootCmd.PersistentFlags().BoolVar(&globalJSON, "json", false, "output as JSON envelope")
	rootCmd.PersistentFlags().StringVar(&globalConfigPath, "config", "", "path to config.toml")
	rootCmd.PersistentFlags().BoolVar(&globalNonInteractive, "non-interactive", false, "disable interactive prompts and qrcode login")
	rootCmd.PersistentFlags().BoolVar(&globalQuiet, "quiet", false, "suppress non-essential stderr logs")

	rootCmd.PersistentFlags().StringVarP(&rssUrl, "url", "u", "", "rss url")
	rootCmd.PersistentFlags().StringVar(&cookies, "cookies", "", "115 cookies")
	rootCmd.PersistentFlags().StringVarP(&rssJsonPath, "rss", "r", "", "rss json path")
	rootCmd.PersistentFlags().BoolVarP(&qrLogin, "qrcode", "q", false, "login 115 by qrcode")
	magnetCmd.Flags().StringVarP(&linkUrl, "link", "l", "", "magnet link")
	magnetCmd.Flags().StringVar(&cid, "cid", "", "cid (mutually exclusive with --dir)")
	magnetCmd.Flags().StringVar(&magnetDir, "dir", "", "cloud target directory path or id:<fid> (mutually exclusive with --cid)")
	magnetCmd.Flags().StringVar(&savepath, "savepath", "", "save path")
	magnetCmd.Flags().StringVar(&textFile, "text", "", "text file")
	magnetCmd.Flags().BoolVar(&magnetStdin, "stdin", false, "read magnet links from stdin (one per line)")
	magnetCmd.Flags().BoolVar(&magnetDryRun, "dry-run", false, "validate inputs and resolve target directory without submitting")
	rootCmd.PersistentFlags().BoolVar(&disableCache, "no-cache", false, "skip checking cache in db.sqlite")
	rootCmd.PersistentFlags().IntVar(&chunkDelay, "chunk-delay", 0, "chunk delay. default 2")
	rootCmd.PersistentFlags().IntVar(&chunkSize, "chunk-size", 0, "chunk size. default 200")
	rootCmd.PersistentFlags().IntVar(&cooldownMinMs, "cooldown-min-ms", 1000, "minimum cooldown between 115 API calls in milliseconds. default 1000")
	rootCmd.PersistentFlags().IntVar(&cooldownMaxMs, "cooldown-max-ms", 1100, "maximum cooldown between 115 API calls in milliseconds. default 1100")
	rootCmd.Flags().IntVar(&clearTaskNum, "clear-task-type", 0, "clear offline task type 1-6 (deprecated: use 'task clear --type')")
	rootCmd.AddCommand(magnetCmd)
	// server subcommand
	serverCmd.Flags().IntVarP(&port, "port", "p", 8115, "server port")
	rootCmd.AddCommand(serverCmd)
}

func buildCLIParams(cmd *cobra.Command) config.CLIParams {
	cliParams := config.CLIParams{
		ConfigPath: globalConfigPath,
		Cookies:    cookies,
		RSSPath:    rssJsonPath,
	}

	if commandFlagChanged(cmd, "no-cache") {
		cliParams.DisableCache = disableCache
		cliParams.DisableCacheSet = true
	}
	if commandFlagChanged(cmd, "chunk-delay") {
		cliParams.ChunkDelay = chunkDelay
		cliParams.ChunkDelaySet = true
	}
	if commandFlagChanged(cmd, "chunk-size") {
		cliParams.ChunkSize = chunkSize
		cliParams.ChunkSizeSet = true
	}
	if commandFlagChanged(cmd, "cooldown-min-ms") {
		cliParams.CooldownMinMs = cooldownMinMs
		cliParams.CooldownMinMsSet = true
	}
	if commandFlagChanged(cmd, "cooldown-max-ms") {
		cliParams.CooldownMaxMs = cooldownMaxMs
		cliParams.CooldownMaxMsSet = true
	}
	if cmd != nil && cmd.Flags().Changed("port") {
		cliParams.Port = port
		cliParams.PortSet = true
	}
	return cliParams
}

func commandFlagChanged(cmd *cobra.Command, name string) bool {
	if cmd == nil {
		return false
	}
	return cmd.Flags().Changed(name) || cmd.InheritedFlags().Changed(name) || cmd.PersistentFlags().Changed(name)
}

func initAgent(cmd *cobra.Command) (*config.Config, error) {
	cliParams := buildCLIParams(cmd)

	cfg, source, err := config.LoadWithOptions(cliParams, config.LoadOptions{Auth: true, Sites: true})
	if err != nil {
		return nil, newCLIError(ExitInvalidArgs, "CONFIG_ERROR", err.Error(), err)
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

	var agentErr error
	if qrLogin {
		if cfg.Auth.Cookies != "" {
			pAgent, agentErr = p115.NewAgent(cfg.Auth.Cookies)
			if agentErr != nil {
				if isNonInteractive(cmd) {
					return nil, newCLIError(ExitInvalidArgs, "NON_INTERACTIVE_UNSUPPORTED", "qrcode login is disabled in non-interactive mode", agentErr)
				}
				pAgent, agentErr = p115.QrcodeLogin()
			}
		} else {
			if isNonInteractive(cmd) {
				return nil, newCLIError(ExitInvalidArgs, "NON_INTERACTIVE_UNSUPPORTED", "qrcode login is disabled in non-interactive mode", nil)
			}
			pAgent, agentErr = p115.QrcodeLogin()
		}
	} else if cfg.Auth.Cookies != "" {
		pAgent, agentErr = p115.NewAgent(cfg.Auth.Cookies)
	} else {
		pAgent, agentErr = p115.New()
	}
	if agentErr != nil {
		return nil, agentErr
	}
	return cfg, nil
}
