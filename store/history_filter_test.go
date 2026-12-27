package store

import (
	"path/filepath"
	"testing"

	"github.com/zhifengle/rss2cloud/rsssite"
)

func TestListHistoryWithFilter(t *testing.T) {
	st, err := NewWithPath(filepath.Join(t.TempDir(), "test.sqlite"))
	if err != nil {
		t.Fatalf("NewWithPath: %v", err)
	}
	defer st.Close()

	if err := st.SaveMagnetItems([]rsssite.MagnetItem{
		{Title: "Frieren Episode 01", Magnet: "magnet:?xt=urn:btih:1"},
		{Title: "Dungeon Meshi 01", Magnet: "magnet:?xt=urn:btih:2"},
		{Title: "Frieren Episode 02", Magnet: "magnet:?xt=urn:btih:3"},
	}, "anime", "https://mikanani.me/RSS/Bangumi?bangumiId=1", []string{"h1", "h2", "h3"}); err != nil {
		t.Fatalf("SaveMagnetItems: %v", err)
	}

	items, total, truncated, err := st.ListHistoryWithFilter(1, "anime", "frieren")
	if err != nil {
		t.Fatalf("ListHistoryWithFilter: %v", err)
	}
	if total != 2 || !truncated || len(items) != 1 || items[0].Title != "Frieren Episode 02" {
		t.Fatalf("unexpected result: total=%d truncated=%v items=%+v", total, truncated, items)
	}
}
