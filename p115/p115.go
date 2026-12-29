package p115

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"sort"
	"strconv"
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
	cookiesMap := parseCookies(cookies)
	var missing []string
	for _, key := range []string{"UID", "CID", "SEID"} {
		if strings.TrimSpace(cookiesMap[key]) == "" {
			missing = append(missing, key)
		}
	}
	if len(missing) > 0 {
		return nil, fmt.Errorf("%w: missing required cookie fields (%s)", cloudfs.ErrAuthRequired, strings.Join(missing, ", "))
	}
	storeInstance, err := store.NewWithPath(databasePath)
	if err != nil {
		return nil, err
	}
	appVer := resolveAppVersion(storeInstance, disableCache)
	agent := newElevengoAgent(appVer)
	err = agent.CredentialImport(&elevengo.Credential{
		UID: cookiesMap["UID"], CID: cookiesMap["CID"], SEID: cookiesMap["SEID"],
		KID: cookiesMap["KID"],
	})
	if err != nil {
		_ = storeInstance.Close()
		return nil, NormalizeError(err)
	}
	return &Agent{
		Agent:         agent,
		StoreInstance: storeInstance,
	}, nil
}

// CacheScope returns a cache isolation key scoped to the signed-in 115 UID and root ID.
func (ag *Agent) CacheScope(rootID string) string {
	if rootID == "" {
		rootID = defaultRootID
	}
	var uid string
	if ag != nil && ag.Agent != nil {
		var cr elevengo.Credential
		ag.Agent.CredentialExport(&cr)
		uid = cr.UID
	}
	return fmt.Sprintf("115:%s:%s", uid, rootID)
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
	err := defaultThrottle.DoWithRetryPolicy(context.Background(), "offline.add", defaultMaxRetryAttempts, defaultMaxInlineWaitMs*time.Millisecond, false, nil, func() error {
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

// UserQuotaInfo combines masked account metadata with cloud storage quota.
type UserQuotaInfo struct {
	UserIDMasked    string `json:"user_id_masked"`
	UserName        string `json:"user_name"`
	IsVIP           bool   `json:"is_vip"`
	TotalBytes      int64  `json:"total_bytes"`
	UsedBytes       int64  `json:"used_bytes"`
	RemainingBytes  int64  `json:"remaining_bytes"`
	TotalFormat     string `json:"total_format,omitempty"`
	UsedFormat      string `json:"used_format,omitempty"`
	RemainingFormat string `json:"remaining_format,omitempty"`
}

// GetUserInfo retrieves the signed-in 115 account info.
func (ag *Agent) GetUserInfo() (elevengo.UserInfo, error) {
	var info elevengo.UserInfo
	err := defaultThrottle.DoWithRetry(context.Background(), "user.get", defaultMaxRetryAttempts, defaultMaxInlineWaitMs*time.Millisecond, nil, func() error {
		return ag.Agent.UserGet(&info)
	})
	if err != nil {
		return info, NormalizeError(err)
	}
	return info, nil
}

// GetStorageInfo retrieves 115 cloud storage space usage.
func (ag *Agent) GetStorageInfo() (elevengo.StorageInfo, error) {
	var info elevengo.StorageInfo
	err := defaultThrottle.DoWithRetry(context.Background(), "storage.stat", defaultMaxRetryAttempts, defaultMaxInlineWaitMs*time.Millisecond, nil, func() error {
		return ag.Agent.StorageStat(&info)
	})
	if err != nil {
		return info, NormalizeError(err)
	}
	return info, nil
}

// GetQuota retrieves masked account info and storage quota together.
func (ag *Agent) GetQuota() (UserQuotaInfo, error) {
	user, err := ag.GetUserInfo()
	if err != nil {
		return UserQuotaInfo{}, err
	}
	space, err := ag.GetStorageInfo()
	if err != nil {
		return UserQuotaInfo{}, err
	}
	return UserQuotaInfo{
		UserIDMasked:    config.MaskValue(strconv.Itoa(user.Id)),
		UserName:        user.Name,
		IsVIP:           user.IsVip,
		TotalBytes:      space.Size,
		UsedBytes:       space.Used,
		RemainingBytes:  space.Avail,
		TotalFormat:     space.FormatSize,
		UsedFormat:      space.FormatUsed,
		RemainingFormat: space.FormatAvail,
	}, nil
}

// OfflineDelete deletes specific offline tasks by info hash.
func (ag *Agent) OfflineDelete(hashes []string, deleteFiles bool) error {
	if len(hashes) == 0 {
		return nil
	}
	var opts []*option.OfflineDeleteOptions
	if deleteFiles {
		opts = append(opts, option.OfflineDelete().DeleteDownloadedFiles())
	}
	err := defaultThrottle.DoWithRetryPolicy(context.Background(), "offline.delete", defaultMaxRetryAttempts, defaultMaxInlineWaitMs*time.Millisecond, false, nil, func() error {
		return ag.Agent.OfflineDelete(hashes, opts...)
	})
	return NormalizeError(err)
}

// FeedPreview summarizes a read-only RSS fetch, filter, and dedup check.
type FeedPreview struct {
	Name          string               `json:"name"`
	URL           string               `json:"url"`
	Fetched       int                  `json:"fetched"`
	Matched       int                  `json:"matched"`
	Filtered      int                  `json:"filtered"`
	SkippedCached int                  `json:"skipped_cached"`
	PendingCount  int                  `json:"pending_count"`
	Items         []rsssite.MagnetItem `json:"items"`
	Errors        []string             `json:"errors,omitempty"`
}

// PreviewRssFeed fetches and filters a feed and checks local DB cache without
// submitting anything to 115. st may be nil to skip cache checks.
func PreviewRssFeed(cfg *rsssite.RssConfig, st *store.Store, skipCache bool) (FeedPreview, error) {
	preview := FeedPreview{
		Name:  cfg.Name,
		URL:   cfg.Url,
		Items: []rsssite.MagnetItem{},
	}
	listRes, err := rsssite.GetMagnetItemListWithError(cfg)
	if err != nil {
		preview.Errors = append(preview.Errors, err.Error())
		return preview, err
	}
	preview.Fetched = listRes.Fetched
	preview.Filtered = listRes.Filtered
	preview.Matched = len(listRes.Items)
	for _, item := range listRes.Items {
		if item.Magnet == "" {
			continue
		}
		if !skipCache && st != nil && st.HasItem(item.Magnet) {
			preview.SkippedCached++
			continue
		}
		preview.Items = append(preview.Items, item)
	}
	preview.PendingCount = len(preview.Items)
	return preview, nil
}

// RunRssFeeds executes the given RSS feed configs. When dryRun is true it skips
// calling 115 offline APIs and skips writing to SQLite.
func (ag *Agent) RunRssFeeds(feeds []rsssite.RssConfig, dryRun bool) (RssRunResult, error) {
	var (
		res      RssRunResult
		firstErr error
	)
	for i, cfg := range feeds {
		cfgCopy := cfg
		res.TotalFeeds++
		if dryRun {
			preview, err := PreviewRssFeed(&cfgCopy, ag.StoreInstance, disableCache)
			summary := FeedRunSummary{
				Name:          preview.Name,
				URL:           preview.URL,
				Fetched:       preview.Fetched,
				Filtered:      preview.Filtered,
				SkippedCached: preview.SkippedCached,
				Errors:        preview.Errors,
			}
			res.Feeds = append(res.Feeds, summary)
			if err != nil {
				res.FailedFeeds++
				if firstErr == nil {
					firstErr = err
				}
			}
			continue
		}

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
		if i != len(feeds)-1 {
			time.Sleep(time.Second * time.Duration(chunkDelay))
		}
	}
	return res, firstErr
}

func (ag *Agent) OfflineClear(num int) (err error) {
	flag := elevengo.OfflineClearFlag(num)
	err = defaultThrottle.DoWithRetryPolicy(context.Background(), "offline.clear", defaultMaxRetryAttempts, defaultMaxInlineWaitMs*time.Millisecond, false, nil, func() error {
		return ag.Agent.OfflineClear(flag)
	})
	return NormalizeError(err)
}

// ListOfflineTasksWithMeta returns current offline downloading tasks from 115
// along with the total upstream task count and whether collection stopped early
// due to limit.
func (ag *Agent) ListOfflineTasksWithMeta(limit int, include func(*elevengo.OfflineTask) bool) ([]elevengo.OfflineTask, int, bool, error) {
	var it elevengo.Iterator[elevengo.OfflineTask]
	err := defaultThrottle.DoWithRetry(context.Background(), "offline.list", defaultMaxRetryAttempts, defaultMaxInlineWaitMs*time.Millisecond, nil, func() error {
		iter, callErr := ag.Agent.OfflineIterate()
		if callErr != nil {
			return callErr
		}
		it = iter
		return nil
	})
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

// SaveCookiesWithError exports the agent credentials and writes them atomically
// to the configured cookie file.
func SaveCookiesWithError(agent *elevengo.Agent) error {
	cr := &elevengo.Credential{}
	agent.CredentialExport(cr)
	cookies := fmt.Sprintf("UID=%s; CID=%s; SEID=%s; KID=%s", cr.UID, cr.CID, cr.SEID, cr.KID)

	// Determine save location using config package
	savePath := determineCookieSavePath()
	if err := config.WriteCookiesFileAtomic(savePath, cookies); err != nil {
		return fmt.Errorf("write cookies to %s: %w", savePath, err)
	}
	return nil
}

func SaveCookies(agent *elevengo.Agent) {
	if err := SaveCookiesWithError(agent); err != nil {
		log.Printf("failed to save cookies: %v\n", err)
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
	storeInstance, storeErr := store.NewWithPath(databasePath)
	var appVer string
	if storeErr == nil {
		appVer = resolveAppVersion(storeInstance, disableCache)
	}
	agent := newElevengoAgent(appVer)
	session := &elevengo.QrcodeSession{}
	// @TODO: add option; default is tv
	err := agent.QrcodeStart(session, option.Qrcode().LoginTv())
	if err != nil {
		if storeInstance != nil {
			_ = storeInstance.Close()
		}
		return nil, err
	}
	err = DisplayQrcode(session.Image)
	if err != nil {
		if storeInstance != nil {
			_ = storeInstance.Close()
		}
		return nil, err
	}
	after := time.Now().Add(2 * time.Minute)
	for {
		time.Sleep(200 * time.Millisecond)
		success, err := agent.QrcodePoll(session)
		if success {
			if err := SaveCookiesWithError(agent); err != nil {
				DisposeQrcode()
				if storeInstance != nil {
					_ = storeInstance.Close()
				}
				return nil, fmt.Errorf("save cookies: %w", err)
			}
			DisposeQrcode()

			if storeInstance == nil {
				storeInstance, err = store.NewWithPath(databasePath)
				if err != nil {
					return nil, err
				}
			}
			return &Agent{
				Agent:         agent,
				StoreInstance: storeInstance,
			}, nil
		}
		if err != nil && err == elevengo.ErrQrcodeCancelled {
			if storeInstance != nil {
				_ = storeInstance.Close()
			}
			return nil, errors.New("login cancelled")
		}
		if time.Now().After(after) {
			if storeInstance != nil {
				_ = storeInstance.Close()
			}
			return nil, errors.New("login timed out")
		}
	}
}

const (
	appVersionCacheKey = "elevengo_app_version"
	appVersionCacheTTL = 24 * time.Hour
	appVersionEndpoint = "https://appversion.115.com/1/web/1.0/api/getMultiVer"
)

var fetchAppVersionFunc = fetchLatestAppVersion

func fetchLatestAppVersion() (string, error) {
	client := &http.Client{Timeout: 5 * time.Second}
	resp, err := client.Get(appVersionEndpoint)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("app version endpoint HTTP %d", resp.StatusCode)
	}
	var payload struct {
		Data map[string]struct {
			VersionCode string `json:"version_code"`
		} `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		return "", err
	}
	if entry, ok := payload.Data["PC-115chrome"]; ok && entry.VersionCode != "" {
		return entry.VersionCode, nil
	}
	return "", errors.New("PC-115chrome version missing from app version response")
}

func resolveAppVersion(st *store.Store, skipCache bool) string {
	if !skipCache && st != nil {
		if ver, ok, err := st.GetMeta(appVersionCacheKey); err == nil && ver != "" && ok {
			return ver
		}
	}
	ver, err := fetchAppVersionFunc()
	if err != nil || ver == "" {
		return ""
	}
	if !skipCache && st != nil {
		_ = st.SetMeta(appVersionCacheKey, ver, appVersionCacheTTL)
	}
	return ver
}

func newElevengoAgent(appVer string) *elevengo.Agent {
	opts := option.Agent()
	if appVer != "" {
		opts.WithVersion(appVer)
	}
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
