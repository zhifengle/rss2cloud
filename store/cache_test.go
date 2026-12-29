package store

import (
	"path/filepath"
	"testing"
	"time"
)

func TestStoreMetaCacheLifecycle(t *testing.T) {
	st, err := NewWithPath(filepath.Join(t.TempDir(), "cache.sqlite"))
	if err != nil {
		t.Fatalf("NewWithPath: %v", err)
	}
	defer st.Close()

	if val, ok, err := st.GetMeta("ver"); err != nil || ok || val != "" {
		t.Fatalf("expected miss, got val=%q ok=%v err=%v", val, ok, err)
	}
	if err := st.SetMeta("ver", "27.0.1", time.Minute); err != nil {
		t.Fatalf("SetMeta: %v", err)
	}
	if val, ok, err := st.GetMeta("ver"); err != nil || !ok || val != "27.0.1" {
		t.Fatalf("expected hit 27.0.1, got val=%q ok=%v err=%v", val, ok, err)
	}
	if err := st.SetMeta("ver", "27.0.2", time.Minute); err != nil {
		t.Fatalf("SetMeta overwrite: %v", err)
	}
	if val, ok, err := st.GetMeta("ver"); err != nil || !ok || val != "27.0.2" {
		t.Fatalf("expected hit 27.0.2, got val=%q ok=%v err=%v", val, ok, err)
	}
	// Force expiry in past.
	if _, err := st.DBInstance.Exec("UPDATE `app_meta` SET `expires_at` = ? WHERE `key` = ?", time.Now().Unix()-10, "ver"); err != nil {
		t.Fatalf("expire meta: %v", err)
	}
	if val, ok, err := st.GetMeta("ver"); err != nil || ok || val != "" {
		t.Fatalf("expected expired miss, got val=%q ok=%v err=%v", val, ok, err)
	}
}

func TestStoreDirCacheScopeExpiryAndInvalidation(t *testing.T) {
	st, err := NewWithPath(filepath.Join(t.TempDir(), "dircache.sqlite"))
	if err != nil {
		t.Fatalf("NewWithPath: %v", err)
	}
	defer st.Close()

	if err := st.SetDirCache("115:u1:0", "10", []byte(`[{"ID":"11"}]`), time.Minute); err != nil {
		t.Fatalf("SetDirCache u1/10: %v", err)
	}
	if err := st.SetDirCache("115:u1:0", "20", []byte(`[{"ID":"21"}]`), time.Minute); err != nil {
		t.Fatalf("SetDirCache u1/20: %v", err)
	}
	if err := st.SetDirCache("115:u2:0", "10", []byte(`[{"ID":"99"}]`), time.Minute); err != nil {
		t.Fatalf("SetDirCache u2/10: %v", err)
	}

	raw, ok, err := st.GetDirCache("115:u1:0", "10")
	if err != nil || !ok || string(raw) != `[{"ID":"11"}]` {
		t.Fatalf("unexpected u1/10: raw=%q ok=%v err=%v", raw, ok, err)
	}
	raw2, ok, err := st.GetDirCache("115:u2:0", "10")
	if err != nil || !ok || string(raw2) != `[{"ID":"99"}]` {
		t.Fatalf("unexpected u2/10: raw=%q ok=%v err=%v", raw2, ok, err)
	}

	blobs, err := st.ListValidDirCache("115:u1:0")
	if err != nil || len(blobs) != 2 {
		t.Fatalf("ListValidDirCache u1: len=%d err=%v", len(blobs), err)
	}

	if err := st.DeleteDirCache("115:u1:0", "10"); err != nil {
		t.Fatalf("DeleteDirCache: %v", err)
	}
	if _, ok, err := st.GetDirCache("115:u1:0", "10"); err != nil || ok {
		t.Fatalf("expected u1/10 deleted, ok=%v err=%v", ok, err)
	}
	if _, ok, err := st.GetDirCache("115:u2:0", "10"); err != nil || !ok {
		t.Fatalf("expected u2/10 unaffected, ok=%v err=%v", ok, err)
	}

	if _, err := st.DBInstance.Exec("UPDATE `fs_dir_cache` SET `expires_at` = ? WHERE `scope` = ? AND `dir_id` = ?", time.Now().Unix()-5, "115:u1:0", "20"); err != nil {
		t.Fatalf("expire dir cache: %v", err)
	}
	if _, ok, err := st.GetDirCache("115:u1:0", "20"); err != nil || ok {
		t.Fatalf("expected expired u1/20 miss, ok=%v err=%v", ok, err)
	}

	if err := st.ClearDirCache("115:u2:0"); err != nil {
		t.Fatalf("ClearDirCache: %v", err)
	}
	if _, ok, err := st.GetDirCache("115:u2:0", "10"); err != nil || ok {
		t.Fatalf("expected u2 cleared, ok=%v err=%v", ok, err)
	}
}

func TestStoreCacheWritesPruneExpiredRows(t *testing.T) {
	st, err := NewWithPath(filepath.Join(t.TempDir(), "prune.sqlite"))
	if err != nil {
		t.Fatalf("NewWithPath: %v", err)
	}
	defer st.Close()

	past := time.Now().Unix() - 10
	if _, err := st.DBInstance.Exec("INSERT INTO `app_meta` (`key`, `value`, `expires_at`) VALUES (?, ?, ?)", "old", "v", past); err != nil {
		t.Fatalf("seed expired meta: %v", err)
	}
	if err := st.SetMeta("new", "v2", time.Minute); err != nil {
		t.Fatalf("SetMeta: %v", err)
	}
	var metaCount int
	if err := st.DBInstance.QueryRow("SELECT COUNT(*) FROM `app_meta` WHERE `key` = 'old'").Scan(&metaCount); err != nil {
		t.Fatalf("count old meta: %v", err)
	}
	if metaCount != 0 {
		t.Fatalf("expected expired meta row pruned, count=%d", metaCount)
	}

	if _, err := st.DBInstance.Exec("INSERT INTO `fs_dir_cache` (`scope`, `dir_id`, `entries_json`, `expires_at`) VALUES (?, ?, ?, ?)", "s1", "old", "[]", past); err != nil {
		t.Fatalf("seed expired dir cache: %v", err)
	}
	if err := st.SetDirCache("s1", "new", []byte("[]"), time.Minute); err != nil {
		t.Fatalf("SetDirCache: %v", err)
	}
	var dirCount int
	if err := st.DBInstance.QueryRow("SELECT COUNT(*) FROM `fs_dir_cache` WHERE `dir_id` = 'old'").Scan(&dirCount); err != nil {
		t.Fatalf("count old dir cache: %v", err)
	}
	if dirCount != 0 {
		t.Fatalf("expected expired dir cache row pruned, count=%d", dirCount)
	}
}
