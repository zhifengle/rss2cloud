package rsssite

import (
	"errors"
	"fmt"
	"log"
	urlPkg "net/url"
	"strings"

	"github.com/dlclark/regexp2"

	"github.com/mmcdole/gofeed"
	"github.com/zhifengle/rss2cloud/request"
)

var (
	ErrInvalidFilterRule = errors.New("rsssite: invalid filter regex")
	ErrUnsupportedSite   = errors.New("rsssite: unsupported site")
)

type MagnetListResult struct {
	Fetched  int
	Filtered int
	Items    []MagnetItem
}

type MagnetSite interface {
	GetMagnet(item *gofeed.Item) string
	GetMagnetItem(item *gofeed.Item) MagnetItem
}

type MagnetItem struct {
	Title       string `json:"title"`
	Link        string `json:"link"`
	Magnet      string `json:"magnet"`
	Description string `json:"description"`
	Content     string `json:"content"`
}

func getSiteWithError(url string) (MagnetSite, error) {
	name := url
	if strings.HasPrefix(url, "http") {
		urlObj, err := urlPkg.Parse(url)
		if err != nil {
			return nil, fmt.Errorf("invalid rss URL %q: %w", url, err)
		}
		name = urlObj.Host
	}
	switch name {
	case "mikanani.me", "mikanime.tv":
		return &Mikanani{}, nil
	case "nyaa.si", "sukebei.nyaa.si":
		return &Nyaa{}, nil
	case "share.dmhy.org":
		return &Dmhy{}, nil
	case "share.acgnx.se", "share.acgnx.net", "www.acgnx.se":
		return &Acgnx{}, nil
	case "rsshub.app":
		return &Rsshub{}, nil
	case "anibt.net":
		return &Anibt{}, nil
	default:
		return nil, fmt.Errorf("%w: [%s]. rss URL: %s", ErrUnsupportedSite, name, url)
	}
}

func getSite(url string) MagnetSite {
	site, err := getSiteWithError(url)
	if err != nil {
		log.Printf("[error] %v\n", err)
		return nil
	}
	return site
}

func GetFeedWithError(url string) (*gofeed.Feed, error) {
	res, err := request.Get(url, nil)
	if err != nil {
		return nil, fmt.Errorf("get rss from %s error: %w", url, err)
	}
	feed, err := gofeed.NewParser().ParseString(res)
	if err != nil {
		return nil, fmt.Errorf("parse rss error: %w", err)
	}
	return feed, nil
}

func GetFeed(url string) *gofeed.Feed {
	feed, err := GetFeedWithError(url)
	if err != nil {
		log.Printf("[error] %v\n", err)
		return nil
	}
	return feed
}

func GetMagnetItemListWithError(config *RssConfig) (MagnetListResult, error) {
	if config == nil {
		return MagnetListResult{}, fmt.Errorf("rss config is nil")
	}
	site, err := getSiteWithError(config.Url)
	if err != nil {
		return MagnetListResult{}, err
	}
	feed, err := GetFeedWithError(config.Url)
	if err != nil {
		return MagnetListResult{}, err
	}
	return magnetItemsFromFeedWithError(feed, site, config)
}

func GetMagnetItemList(config *RssConfig) []MagnetItem {
	res, err := GetMagnetItemListWithError(config)
	if err != nil {
		log.Printf("[error] %v\n", err)
		return nil
	}
	return res.Items
}

func magnetItemsFromFeedWithError(feed *gofeed.Feed, site MagnetSite, config *RssConfig) (MagnetListResult, error) {
	whiteRe, err := compileFilter(config.Filter)
	if err != nil {
		return MagnetListResult{}, fmt.Errorf("invalid filter rule %q: %w", config.Filter, err)
	}
	blackRe, err := compileFilter(config.Exclude)
	if err != nil {
		return MagnetListResult{}, fmt.Errorf("invalid exclude rule %q: %w", config.Exclude, err)
	}
	result := MagnetListResult{
		Fetched: len(feed.Items),
	}
	for _, item := range feed.Items {
		if !matchRule(item.Title, config.Filter, whiteRe) {
			result.Filtered++
			continue
		}
		if config.Exclude != "" && matchRule(item.Title, config.Exclude, blackRe) {
			result.Filtered++
			continue
		}
		result.Items = append(result.Items, site.GetMagnetItem(item))
	}
	return result, nil
}

func magnetItemsFromFeed(feed *gofeed.Feed, site MagnetSite, config *RssConfig) []MagnetItem {
	res, err := magnetItemsFromFeedWithError(feed, site, config)
	if err != nil {
		log.Printf("[error] %v\n", err)
		return nil
	}
	return res.Items
}

// compileFilter compiles a /regex/ rule into a regexp2 pattern.
// A plain substring rule returns nil and is matched via strings.Contains.
func compileFilter(rule string) (*regexp2.Regexp, error) {
	if strings.HasPrefix(rule, "/") && strings.HasSuffix(rule, "/") && len(rule) >= 2 {
		re, err := regexp2.Compile(rule[1:len(rule)-1], 0)
		if err != nil {
			return nil, fmt.Errorf("%w: %v", ErrInvalidFilterRule, err)
		}
		return re, nil
	}
	return nil, nil
}

// matchRule reports whether title matches the filter rule.
// An empty rule matches everything.
func matchRule(title, rule string, re *regexp2.Regexp) bool {
	if rule == "" {
		return true
	}
	if re != nil {
		m, _ := re.MatchString(title)
		return m
	}
	return strings.Contains(title, rule)
}

func GetMagnetByEnclosure(item *gofeed.Item) string {
	if len(item.Enclosures) == 0 {
		return ""
	}
	// find enclosure by type == "application/x-bittorrent" or url has prefix magnet:?
	for _, enclosure := range item.Enclosures {
		if enclosure.Type == "application/x-bittorrent" || strings.HasPrefix(enclosure.URL, "magnet:?") {
			lst := strings.Split(enclosure.URL, "&dn=")
			if len(lst) != 2 {
				return enclosure.URL
			}
			return lst[0]
		}
	}
	return ""
}
