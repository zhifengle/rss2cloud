package p115

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/deadblue/elevengo"
	"github.com/deadblue/elevengo/option"
	"github.com/zhifengle/rss2cloud/cloudfs"
	"github.com/zhifengle/rss2cloud/config"
	"github.com/zhifengle/rss2cloud/request"
	"github.com/zhifengle/rss2cloud/rsssite"
	"github.com/zhifengle/rss2cloud/store"
)

var disableCache = false
var defaultChunkSize = 200
var chunkDelay = 2
var cooldownMinMs uint
var cooldownMaxMs uint
var databasePath = "db.sqlite"
var configPath = ""
var cookiesSavePath = ""

type Option struct {
	DisableCache  bool
	ChunkDelay    int
	ChunkSize     int
	CooldownMinMs int
	CooldownMaxMs int
	DatabasePath  string
	ConfigPath    string
	CookiesPath   string
}

func SetOption(opt Option) {
	disableCache = opt.DisableCache
	chunkDelay = 2
	if opt.ChunkDelay > 0 {
		chunkDelay = opt.ChunkDelay
	}
	defaultChunkSize = 200
	if opt.ChunkSize > 0 {
		defaultChunkSize = opt.ChunkSize
	}
	cooldownMinMs = 0
	cooldownMaxMs = 0
	if opt.CooldownMinMs > 0 {
		cooldownMinMs = uint(opt.CooldownMinMs)
	}
	if opt.CooldownMaxMs > 0 {
		cooldownMaxMs = uint(opt.CooldownMaxMs)
	}
	if cooldownMinMs > 0 && cooldownMaxMs == 0 {
		cooldownMaxMs = cooldownMinMs
	}
	if cooldownMaxMs > 0 && cooldownMaxMs < cooldownMinMs {
		cooldownMaxMs = cooldownMinMs
	}
	if opt.DatabasePath != "" {
		databasePath = opt.DatabasePath
	}
	configPath = opt.ConfigPath
	cookiesSavePath = opt.CookiesPath
}

type Agent struct {
	Agent         *elevengo.Agent
	StoreInstance *store.Store
}

func parseCookies(cookiesString string) map[string]string {
	cookies := make(map[string]string)

	// Split the cookies string into individual cookies
	cookiePairs := strings.Split(cookiesString, ";")

	// Parse each cookie into key-value pair
	for _, cookiePair := range cookiePairs {
		cookie := strings.TrimSpace(cookiePair)
		cookieParts := strings.SplitN(cookie, "=", 2)
		if len(cookieParts) == 2 {
			key := cookieParts[0]
			value := cookieParts[1]
			cookies[key] = value
		}
	}

	return cookies
}

func New() (*Agent, error) {
	cookies, err := LoadCookiesWithError()
	if err != nil {
		return nil, err
	}
	if cookies != "" {
		agent, err := NewAgent(cookies)
		// cookies is invalid
		if err != nil {
			return nil, err
		}
		return agent, nil
	}
	return nil, fmt.Errorf("%w: cookies are empty or not configured", cloudfs.ErrAuthRequired)
}

func NewAgentByQrcode() (*Agent, error) {
	cookies, err := LoadCookiesWithError()
	if err != nil {
		return nil, err
	}
	if cookies != "" {
		agent, err := NewAgent(cookies)
		// cookies is invalid
		if err != nil {
			return QrcodeLogin()
		}
		return agent, nil
	}
	return QrcodeLogin()
}
func NewAgentByConfig() (*Agent, error) {
	config := request.ReadNodeSiteConfig()
	if p115Config, ok := config["115.com"]; ok {
		cookies, ok := p115Config.Headers["cookie"]
		if !ok {
			cookies = p115Config.Headers["Cookie"]
		}
		if cookies == "" {
			return nil, errors.New("115 cookie is empty")
		}
		return NewAgent(cookies)
	}
	return nil, errors.New("no 115.com config in node-site-config.json")
}

func NewAgent(cookies string) (*Agent, error) {
	agent := newElevengoAgent()
	cookiesMap := parseCookies(cookies)
	err := agent.CredentialImport(&elevengo.Credential{
		UID: cookiesMap["UID"], CID: cookiesMap["CID"], SEID: cookiesMap["SEID"],
		KID: cookiesMap["KID"],
	})
	if err != nil {
		return nil, NormalizeError(err)
	}
	storeInstance, err := store.NewWithPath(databasePath)
	if err != nil {
		return nil, err
	}
	return &Agent{
		Agent:         agent,
		StoreInstance: storeInstance,
	}, nil
}

func chunkBy[T any](items []T, chunkSize int) (chunks [][]T) {
	for chunkSize < len(items) {
		items, chunks = items[chunkSize:], append(chunks, items[0:chunkSize:chunkSize])
	}
	return append(chunks, items)
}

// MagnetSubmitResult summarises a manual magnet submission.
type MagnetSubmitResult struct {
	Requested int      `json:"requested"`
	Submitted int      `json:"submitted"`
	Rejected  int      `json:"rejected"`
	Hashes    []string `json:"hashes"`
	TargetCID string   `json:"target_cid,omitempty"`
	SavePath  string   `json:"savepath,omitempty"`
	Errors    []string `json:"errors,omitempty"`
}

// FeedRunSummary summarises a single RSS feed execution.
type FeedRunSummary struct {
	Name          string   `json:"name"`
	URL           string   `json:"url"`
	Fetched       int      `json:"fetched"`
	Filtered      int      `json:"filtered"`
	SkippedCached int      `json:"skipped_cached"`
	Submitted     int      `json:"submitted"`
	Rejected      int      `json:"rejected"`
	Errors        []string `json:"errors,omitempty"`
}

// RssRunResult summarises one or more RSS feed executions.
type RssRunResult struct {
	Feeds       []FeedRunSummary `json:"feeds"`
	TotalFeeds  int              `json:"total_feeds"`
	FailedFeeds int              `json:"failed_feeds"`
}

func (ag *Agent) offlineAddURLWithThrottle(urls []string, opts *option.OfflineAddOptions) ([]string, error) {
	var hashes []string
	err := defaultThrottle.DoWithRetry(context.Background(), "offline.add", defaultMaxRetryAttempts, defaultMaxInlineWaitMs*time.Millisecond, nil, func() error {
		h, callErr := ag.Agent.OfflineAddUrl(urls, opts)
		if callErr != nil {
			return callErr
		}
		hashes = h
		return nil
	})
	if err != nil {
		return nil, NormalizeError(err)
	}
	return hashes, nil
}

func (ag *Agent) addCloudTasksWithSummary(magnetItems []rsssite.MagnetItem, cfg *rsssite.RssConfig) (FeedRunSummary, error) {
	summary := FeedRunSummary{
		Name: cfg.Name,
		URL:  cfg.Url,
	}
	emptyNum := 0
	filterdItems := make([]rsssite.MagnetItem, 0)
	for _, item := range magnetItems {
		if item.Magnet == "" {
			emptyNum++
			summary.Rejected++
			continue
		}
		if disableCache || !ag.StoreInstance.HasItem(item.Magnet) {
			filterdItems = append(filterdItems, item)
		} else {
			summary.SkippedCached++
		}
	}
	if emptyNum != 0 {
		log.Printf("[warning] [%s] has %d empty task\n", cfg.Name, emptyNum)
	}
	if len(filterdItems) == 0 {
		log.Printf("[%s] has 0 task\n", cfg.Name)
		return summary, nil
	}
	chunks := chunkBy(filterdItems, defaultChunkSize)
	for i, items := range chunks {
		urls := make([]string, 0, len(items))
		for _, item := range items {
			urls = append(urls, item.Magnet)
		}
		hashes, err := ag.offlineAddURLWithThrottle(urls, &option.OfflineAddOptions{SaveDirId: cfg.Cid, SavePath: cfg.SavePath})
		if err != nil {
			log.Printf("Add offline error: %s\n", err)
			summary.Errors = append(summary.Errors, err.Error())
			return summary, err
		}
		successfulItems, successfulHashes := successfulMagnetItems(items, hashes, func(item rsssite.MagnetItem) {
			summary.Rejected++
			log.Printf("[warning] [%s] offline task was not accepted: %s\n", cfg.Name, item.Title)
		})
		summary.Submitted += len(successfulItems)
		log.Printf("[%s] [%s] add %d/%d tasks\n", cfg.Name, cfg.Url, len(successfulItems), len(urls))
		if err := ag.StoreInstance.SaveMagnetItems(successfulItems, cfg.Name, cfg.Url, successfulHashes); err != nil {
			log.Printf("Save magnet items error: %s\n", err)
			summary.Errors = append(summary.Errors, err.Error())
			return summary, err
		}
		if i != len(chunks)-1 {
			time.Sleep(time.Second * time.Duration(chunkDelay))
		}
	}
	return summary, nil
}

func (ag *Agent) addCloudTasks(magnetItems []rsssite.MagnetItem, config *rsssite.RssConfig) {
	_, _ = ag.addCloudTasksWithSummary(magnetItems, config)
}

func successfulMagnetItems(items []rsssite.MagnetItem, hashes []string, rejected func(rsssite.MagnetItem)) ([]rsssite.MagnetItem, []string) {
	successfulItems := make([]rsssite.MagnetItem, 0, len(items))
	successfulHashes := make([]string, 0, len(items))
	for i, item := range items {
		if i >= len(hashes) || hashes[i] == "" {
			if rejected != nil {
				rejected(item)
			}
			continue
		}
		successfulItems = append(successfulItems, item)
		successfulHashes = append(successfulHashes, hashes[i])
	}
	return successfulItems, successfulHashes
}

func (ag *Agent) AddRssUrlTaskWithResult(url string) (RssRunResult, error) {
	cfg, err := rsssite.GetRssConfigByURLWithError(url)
	if err != nil {
		return RssRunResult{TotalFeeds: 1, FailedFeeds: 1}, err
	}
	listRes, err := rsssite.GetMagnetItemListWithError(cfg)
	if err != nil {
		summary := FeedRunSummary{
			Name:   cfg.Name,
			URL:    cfg.Url,
			Errors: []string{err.Error()},
		}
		return RssRunResult{
			Feeds:       []FeedRunSummary{summary},
			TotalFeeds:  1,
			FailedFeeds: 1,
		}, err
	}
	summary, addErr := ag.addCloudTasksWithSummary(listRes.Items, cfg)
	summary.Fetched = listRes.Fetched
	summary.Filtered = listRes.Filtered
	res := RssRunResult{
		Feeds:      []FeedRunSummary{summary},
		TotalFeeds: 1,
	}
	if addErr != nil {
		res.FailedFeeds = 1
		return res, addErr
	}
	return res, nil
}

func (ag *Agent) AddRssUrlTask(url string) {
	_, _ = ag.AddRssUrlTaskWithResult(url)
}

func (ag *Agent) ExecuteAllRssTaskWithResult() (RssRunResult, error) {
	rssDict, err := rsssite.ReadRssConfigDictWithError()
	if err != nil {
		return RssRunResult{}, err
	}
	hosts := make([]string, 0, len(*rssDict))
	for host := range *rssDict {
		hosts = append(hosts, host)
	}
	sort.Strings(hosts)

	var (
		res      RssRunResult
		firstErr error
	)
	for _, host := range hosts {
		configs := (*rssDict)[host]
		for i, cfg := range configs {
			cfgCopy := cfg
			res.TotalFeeds++
			listRes, listErr := rsssite.GetMagnetItemListWithError(&cfgCopy)
			if listErr != nil {
				summary := FeedRunSummary{
					Name:   cfgCopy.Name,
					URL:    cfgCopy.Url,
					Errors: []string{listErr.Error()},
				}
				res.Feeds = append(res.Feeds, summary)
				res.FailedFeeds++
				if firstErr == nil {
					firstErr = listErr
				}
				continue
			}
			summary, addErr := ag.addCloudTasksWithSummary(listRes.Items, &cfgCopy)
			summary.Fetched = listRes.Fetched
			summary.Filtered = listRes.Filtered
			res.Feeds = append(res.Feeds, summary)
			if addErr != nil {
				res.FailedFeeds++
				if firstErr == nil {
					firstErr = addErr
				}
			}
			if i != len(configs)-1 {
				time.Sleep(time.Second * time.Duration(chunkDelay))
			}
		}
	}
	return res, firstErr
}

func (ag *Agent) ExecuteAllRssTask() {
	_, _ = ag.ExecuteAllRssTaskWithResult()
}

func (ag *Agent) AddMagnetTaskWithResult(magnets []string, cid string, savepath string) (MagnetSubmitResult, error) {
	res := MagnetSubmitResult{
		Requested: len(magnets),
		Hashes:    []string{},
		TargetCID: cid,
		SavePath:  savepath,
	}
	if len(magnets) == 0 {
		return res, fmt.Errorf("%w: magnets is empty", cloudfs.ErrInvalidName)
	}
	chunks := chunkBy(magnets, defaultChunkSize)
	for i, urls := range chunks {
		hashes, err := ag.offlineAddURLWithThrottle(urls, &option.OfflineAddOptions{SaveDirId: cid, SavePath: savepath})
		if err != nil {
			log.Printf("Add offline error: %s\n", err)
			res.Errors = append(res.Errors, err.Error())
			res.Rejected += len(magnets) - res.Submitted - res.Rejected
			return res, err
		}
		for idx := range urls {
			if idx < len(hashes) && hashes[idx] != "" {
				res.Submitted++
				res.Hashes = append(res.Hashes, hashes[idx])
			} else {
				res.Rejected++
			}
		}
		log.Printf("[magnet] add %d/%d tasks\n", res.Submitted, len(magnets))
		if i != len(chunks)-1 {
			time.Sleep(time.Second * time.Duration(chunkDelay))
		}
	}
	return res, nil
}

func (ag *Agent) AddMagnetTask(magnets []string, cid string, savepath string) {
	_, _ = ag.AddMagnetTaskWithResult(magnets, cid, savepath)
}

func (ag *Agent) OfflineClear(num int) (err error) {
	flag := elevengo.OfflineClearFlag(num)
	return NormalizeError(ag.Agent.OfflineClear(flag))
}

// ListOfflineTasksWithMeta returns current offline downloading tasks from 115
// along with the total upstream task count and whether collection stopped early
// due to limit.
func (ag *Agent) ListOfflineTasksWithMeta(limit int, include func(*elevengo.OfflineTask) bool) ([]elevengo.OfflineTask, int, bool, error) {
	it, err := ag.Agent.OfflineIterate()
	if err != nil {
		return nil, 0, false, NormalizeError(err)
	}
	total := it.Count()
	var tasks []elevengo.OfflineTask
	seen := 0
	for _, t := range it.Items() {
		seen++
		if include != nil && !include(t) {
			continue
		}
		tasks = append(tasks, *t)
		if limit > 0 && len(tasks) >= limit {
			truncated := seen < total
			return tasks, total, truncated, nil
		}
	}
	if seen < total {
		return nil, total, false, fmt.Errorf("offline task listing stopped early: received %d of %d tasks", seen, total)
	}
	return tasks, total, false, nil
}

// ListOfflineTasks returns current offline downloading tasks from 115.
// A positive limit stops remote pagination as soon as enough matching tasks
// have been collected. A nil include function matches every task.
func (ag *Agent) ListOfflineTasks(limit int, include func(*elevengo.OfflineTask) bool) ([]elevengo.OfflineTask, error) {
	tasks, _, _, err := ag.ListOfflineTasksWithMeta(limit, include)
	return tasks, err
}

func SaveCookies(agent *elevengo.Agent) {
	cr := &elevengo.Credential{}
	agent.CredentialExport(cr)
	cookies := fmt.Sprintf("UID=%s; CID=%s; SEID=%s; KID=%s", cr.UID, cr.CID, cr.SEID, cr.KID)

	// Determine save location using config package
	savePath := determineCookieSavePath()
	if err := os.WriteFile(savePath, []byte(cookies), 0600); err != nil {
		log.Printf("failed to save cookies to %s: %v\n", savePath, err)
	}
}

func LoadCookies() string {
	cookies, err := LoadCookiesWithError()
	if err != nil {
		return ""
	}
	return cookies
}

func LoadCookiesWithError() (string, error) {
	cfg, _, err := config.LoadWithOptions(config.CLIParams{ConfigPath: configPath}, config.LoadOptions{Auth: true})
	if err != nil {
		return "", err
	}
	return cfg.Auth.Cookies, nil
}

// determineCookieSavePath determines where to save cookies based on configuration source
// Priority: explicit CookiesPath > original file > TOML cookies_file > current directory .cookies
func determineCookieSavePath() string {
	if cookiesSavePath != "" {
		return cookiesSavePath
	}
	_, source, err := config.LoadWithOptions(config.CLIParams{ConfigPath: configPath}, config.LoadOptions{Auth: true})
	if err != nil {
		// Fallback to current directory if config loading fails
		return config.ExistingCookiePathOrDefault()
	}

	// Priority 1: Use the file that was originally read
	if source.CookiesPath != "" {
		return source.CookiesPath
	}

	// Priority 2: Use TOML-configured cookies_file
	if source.TOMLPath != "" {
		cfg, err := config.LoadTOML(source.TOMLPath)
		if err == nil && cfg.Auth.CookiesFile != "" {
			return config.ResolveCookiesFile(cfg.Auth.CookiesFile, source.TOMLPath)
		}
	}

	// Priority 3: Fallback to current directory
	return config.ExistingCookiePathOrDefault()
}

func QrcodeLogin() (*Agent, error) {
	agent := newElevengoAgent()
	session := &elevengo.QrcodeSession{}
	// @TODO: add option; default is tv
	err := agent.QrcodeStart(session, option.Qrcode().LoginTv())
	if err != nil {
		return nil, err
	}
	err = DisplayQrcode(session.Image)
	if err != nil {
		return nil, err
	}
	after := time.Now().Add(2 * time.Minute)
	for {
		time.Sleep(200 * time.Millisecond)
		success, err := agent.QrcodePoll(session)
		if success {
			SaveCookies(agent)
			DisposeQrcode()

			storeInstance, err := store.NewWithPath(databasePath)
			if err != nil {
				return nil, err
			}
			return &Agent{
				Agent:         agent,
				StoreInstance: storeInstance,
			}, nil
		}
		if err != nil && err == elevengo.ErrQrcodeCancelled {
			return nil, errors.New("login cancelled")
		}
		if time.Now().After(after) {
			return nil, errors.New("login timed out")
		}
	}
}

func newElevengoAgent() *elevengo.Agent {
	opts := option.Agent()
	if cooldownMinMs > 0 || cooldownMaxMs > 0 {
		minMs := cooldownMinMs
		maxMs := cooldownMaxMs
		if maxMs == 0 {
			maxMs = minMs
		}
		if maxMs < minMs {
			maxMs = minMs
		}
		opts.WithCooldown(minMs, maxMs)
	}
	return elevengo.New(opts)
}
