package store

import (
	"database/sql"
	"errors"
	"strings"
	"time"
)

const (
	cachePruneInterval     = 10 * time.Second
	deleteDirCacheChunkLen = 500
)

func (s *Store) shouldPrune(last *time.Time, now time.Time) bool {
	s.pruneMu.Lock()
	defer s.pruneMu.Unlock()
	if last.IsZero() || now.Sub(*last) >= cachePruneInterval {
		*last = now
		return true
	}
	return false
}

// GetMeta returns a non-expired metadata value for key.
func (s *Store) GetMeta(key string) (string, bool, error) {
	if s == nil || s.DBInstance == nil || key == "" {
		return "", false, nil
	}
	var value string
	err := s.DBInstance.QueryRow(
		"SELECT `value` FROM `app_meta` WHERE `key` = ? AND `expires_at` > ?",
		key, time.Now().Unix(),
	).Scan(&value)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return value, true, nil
}

// SetMeta stores a metadata value with the given TTL. Non-positive TTL deletes the key.
func (s *Store) SetMeta(key, value string, ttl time.Duration) error {
	if s == nil || s.DBInstance == nil || key == "" {
		return nil
	}
	if ttl <= 0 {
		_, err := s.DBInstance.Exec("DELETE FROM `app_meta` WHERE `key` = ?", key)
		return err
	}
	now := time.Now()
	nowUnix := now.Unix()
	expiresAt := now.Add(ttl).Unix()
	if expiresAt <= nowUnix {
		expiresAt = nowUnix + 1
	}
	if s.shouldPrune(&s.lastMetaPrune, now) {
		_, _ = s.DBInstance.Exec("DELETE FROM `app_meta` WHERE `expires_at` <= ?", nowUnix)
	}
	_, err := s.DBInstance.Exec(
		"INSERT OR REPLACE INTO `app_meta` (`key`, `value`, `expires_at`) VALUES (?, ?, ?)",
		key, value, expiresAt,
	)
	return err
}

// DirCacheEntry holds a persisted directory listing with its write and expiry timestamps.
type DirCacheEntry struct {
	EntriesJSON []byte
	UpdatedAt   time.Time
	ExpiresAt   time.Time
}

// GetDirCache returns the cached JSON listing and timestamps for (scope, dirID) if non-expired.
func (s *Store) GetDirCache(scope, dirID string) (DirCacheEntry, bool, error) {
	if s == nil || s.DBInstance == nil || scope == "" || dirID == "" {
		return DirCacheEntry{}, false, nil
	}
	var (
		raw         string
		updatedAtMs int64
		expiresAt   int64
	)
	err := s.DBInstance.QueryRow(
		"SELECT `entries_json`, `updated_at_ms`, `expires_at` FROM `fs_dir_cache` WHERE `scope` = ? AND `dir_id` = ? AND `expires_at` > ?",
		scope, dirID, time.Now().Unix(),
	).Scan(&raw, &updatedAtMs, &expiresAt)
	if errors.Is(err, sql.ErrNoRows) {
		return DirCacheEntry{}, false, nil
	}
	if err != nil {
		return DirCacheEntry{}, false, err
	}
	entry := DirCacheEntry{
		EntriesJSON: []byte(raw),
		ExpiresAt:   time.Unix(expiresAt, 0),
	}
	if updatedAtMs > 0 {
		entry.UpdatedAt = time.UnixMilli(updatedAtMs)
	}
	return entry, true, nil
}

// SetDirCache stores a directory listing JSON blob with the given TTL.
// Non-positive TTL deletes the entry instead.
func (s *Store) SetDirCache(scope, dirID string, entriesJSON []byte, ttl time.Duration) error {
	if s == nil || s.DBInstance == nil || scope == "" || dirID == "" {
		return nil
	}
	if ttl <= 0 {
		_, err := s.DBInstance.Exec(
			"DELETE FROM `fs_dir_cache` WHERE `scope` = ? AND `dir_id` = ?",
			scope, dirID,
		)
		return err
	}
	now := time.Now()
	nowUnix := now.Unix()
	expiresAt := now.Add(ttl).Unix()
	if expiresAt <= nowUnix {
		expiresAt = nowUnix + 1
	}
	if s.shouldPrune(&s.lastDirPrune, now) {
		_, _ = s.DBInstance.Exec("DELETE FROM `fs_dir_cache` WHERE `expires_at` <= ?", nowUnix)
	}
	_, err := s.DBInstance.Exec(
		"INSERT OR REPLACE INTO `fs_dir_cache` (`scope`, `dir_id`, `entries_json`, `updated_at_ms`, `expires_at`) VALUES (?, ?, ?, ?, ?)",
		scope, dirID, string(entriesJSON), now.UnixMilli(), expiresAt,
	)
	return err
}

// DeleteDirCache removes cached directory listings for the given dirIDs within scope.
func (s *Store) DeleteDirCache(scope string, dirIDs ...string) error {
	if s == nil || s.DBInstance == nil || scope == "" || len(dirIDs) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(dirIDs))
	unique := make([]string, 0, len(dirIDs))
	for _, dirID := range dirIDs {
		if dirID == "" {
			continue
		}
		if _, dup := seen[dirID]; dup {
			continue
		}
		seen[dirID] = struct{}{}
		unique = append(unique, dirID)
	}
	if len(unique) == 0 {
		return nil
	}

	execChunk := func(execFn func(string, ...any) (sql.Result, error), chunk []string) error {
		placeholders := strings.Repeat("?,", len(chunk))
		placeholders = placeholders[:len(placeholders)-1]
		args := make([]any, 0, len(chunk)+1)
		args = append(args, scope)
		for _, id := range chunk {
			args = append(args, id)
		}
		_, err := execFn("DELETE FROM `fs_dir_cache` WHERE `scope` = ? AND `dir_id` IN ("+placeholders+")", args...)
		return err
	}

	if len(unique) <= deleteDirCacheChunkLen {
		return execChunk(s.DBInstance.Exec, unique)
	}

	tx, err := s.DBInstance.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for start := 0; start < len(unique); start += deleteDirCacheChunkLen {
		end := start + deleteDirCacheChunkLen
		if end > len(unique) {
			end = len(unique)
		}
		if err := execChunk(tx.Exec, unique[start:end]); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// ClearDirCache deletes all cached directory listings within scope.
func (s *Store) ClearDirCache(scope string) error {
	if s == nil || s.DBInstance == nil || scope == "" {
		return nil
	}
	_, err := s.DBInstance.Exec("DELETE FROM `fs_dir_cache` WHERE `scope` = ?", scope)
	return err
}

// ListValidDirCache returns all non-expired entries_json blobs within scope.
// When maxAge > 0, entries written earlier than now-maxAge (or legacy rows
// missing updated_at_ms) are excluded.
func (s *Store) ListValidDirCache(scope string, maxAge time.Duration) ([][]byte, error) {
	if s == nil || s.DBInstance == nil || scope == "" {
		return nil, nil
	}
	now := time.Now()
	var (
		rows *sql.Rows
		err  error
	)
	if maxAge > 0 {
		minUpdatedAtMs := now.Add(-maxAge).UnixMilli()
		rows, err = s.DBInstance.Query(
			"SELECT `entries_json` FROM `fs_dir_cache` WHERE `scope` = ? AND `expires_at` > ? AND `updated_at_ms` > 0 AND `updated_at_ms` > ? ORDER BY `expires_at` DESC",
			scope, now.Unix(), minUpdatedAtMs,
		)
	} else {
		rows, err = s.DBInstance.Query(
			"SELECT `entries_json` FROM `fs_dir_cache` WHERE `scope` = ? AND `expires_at` > ? ORDER BY `expires_at` DESC",
			scope, now.Unix(),
		)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out [][]byte
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		out = append(out, []byte(raw))
	}
	return out, rows.Err()
}
