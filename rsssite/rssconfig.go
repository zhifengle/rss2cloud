package rsssite

import (
	urlPkg "net/url"
	"sort"
	"strings"

	"github.com/zhifengle/rss2cloud/config"
)

var (
	RssConfigDict map[string][]RssConfig
	rssJsonPath   string
	configPath    string
)

type RssConfig struct {
	Name       string `json:"name"`
	Url        string `json:"url"`
	Cid        string `json:"cid,omitempty"`
	SavePath   string `json:"savepath,omitempty"`
	Filter     string `json:"filter,omitempty"`
	Exclude    string `json:"exclude,omitempty"`
	Expiration uint   `json:"expiration,omitempty"`
}

func SetRssJsonPath(p string) {
	rssJsonPath = p
}

func SetConfigPath(p string) {
	configPath = p
}

func ReadRssConfigDictWithError() (*map[string][]RssConfig, error) {
	cfg, _, err := config.LoadWithOptions(config.CLIParams{ConfigPath: configPath, RSSPath: rssJsonPath}, config.LoadOptions{RSS: true})
	if err != nil {
		return nil, err
	}

	result := make(map[string][]RssConfig)
	for site, configs := range cfg.RSS {
		siteConfigs := make([]RssConfig, len(configs))
		for i, c := range configs {
			siteConfigs[i] = RssConfig{
				Name:       c.Name,
				Url:        c.Url,
				Cid:        c.Cid,
				SavePath:   c.SavePath,
				Filter:     c.Filter,
				Exclude:    c.Exclude,
				Expiration: c.Expiration,
			}
		}
		result[site] = siteConfigs
	}

	RssConfigDict = result
	return &result, nil
}

func ReadRssConfigDict() *map[string][]RssConfig {
	dict, err := ReadRssConfigDictWithError()
	if err != nil {
		return nil
	}
	return dict
}

func GetRssConfigByURLWithError(url string) (*RssConfig, error) {
	urlObj, err := urlPkg.Parse(url)
	if err != nil {
		return nil, err
	}
	dict, err := ReadRssConfigDictWithError()
	if err != nil {
		return nil, err
	}
	configs, ok := (*dict)[urlObj.Host]
	if !ok {
		return &RssConfig{
			Url: url,
		}, nil
	}
	for _, cfg := range configs {
		if IsSameRSSURL(cfg.Url, url) {
			c := cfg
			return &c, nil
		}
	}
	return &RssConfig{
		Url: url,
	}, nil
}

func GetRssConfigByURL(url string) *RssConfig {
	cfg, err := GetRssConfigByURLWithError(url)
	if err != nil {
		return nil
	}
	return cfg
}

// IsSameRSSURL reports whether two RSS URLs point to the same feed after
// normalization.
func IsSameRSSURL(left string, right string) bool {
	if left == right {
		return true
	}
	return normalizeRSSURL(left) == normalizeRSSURL(right)
}

func normalizeRSSURL(raw string) string {
	u, err := urlPkg.Parse(raw)
	if err != nil {
		return raw
	}

	host := strings.ToLower(u.Hostname())
	port := u.Port()
	if port != "" {
		host = host + ":" + port
	}

	path := strings.TrimSuffix(u.EscapedPath(), "/")
	query := u.Query()
	keys := make([]string, 0, len(query))
	for key := range query {
		keys = append(keys, key)
	}
	sort.Strings(keys)

	queryParts := make([]string, 0)
	for _, key := range keys {
		values := query[key]
		sort.Strings(values)
		escapedKey := urlPkg.QueryEscape(key)
		for _, value := range values {
			queryParts = append(queryParts, escapedKey+"="+urlPkg.QueryEscape(value))
		}
	}

	normalized := host + path
	if len(queryParts) > 0 {
		normalized += "?" + strings.Join(queryParts, "&")
	}
	return normalized
}
