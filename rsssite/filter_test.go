package rsssite

import (
	"errors"
	"testing"

	"github.com/mmcdole/gofeed"
)

func TestCompileFilterInvalidRegexReturnsError(t *testing.T) {
	_, err := compileFilter("/[unclosed/")
	if !errors.Is(err, ErrInvalidFilterRule) {
		t.Fatalf("expected ErrInvalidFilterRule, got %v", err)
	}
}

func TestMagnetItemsFromFeedInvalidFilterDoesNotPanic(t *testing.T) {
	feed := &gofeed.Feed{Items: []*gofeed.Item{{Title: "ep01"}}}
	_, err := magnetItemsFromFeedWithError(feed, &Mikanani{}, &RssConfig{Filter: "/[bad/"})
	if !errors.Is(err, ErrInvalidFilterRule) {
		t.Fatalf("expected ErrInvalidFilterRule for filter, got %v", err)
	}
	_, err = magnetItemsFromFeedWithError(feed, &Mikanani{}, &RssConfig{Exclude: "/(unclosed/"})
	if !errors.Is(err, ErrInvalidFilterRule) {
		t.Fatalf("expected ErrInvalidFilterRule for exclude, got %v", err)
	}
}

func TestMagnetItemsFromFeedCountsFiltered(t *testing.T) {
	feed := &gofeed.Feed{
		Items: []*gofeed.Item{
			{Title: "Frieren 01 1080p"},
			{Title: "Frieren 02 720p"},
			{Title: "Other 01 1080p"},
		},
	}
	res, err := magnetItemsFromFeedWithError(feed, &Mikanani{}, &RssConfig{
		Filter:  "/Frieren/",
		Exclude: "/720p/",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if res.Fetched != 3 || res.Filtered != 2 || len(res.Items) != 1 {
		t.Fatalf("unexpected result: fetched=%d filtered=%d items=%d", res.Fetched, res.Filtered, len(res.Items))
	}
}
