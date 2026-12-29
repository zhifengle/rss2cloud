package store

import (
	"database/sql"
	"errors"
	"time"
)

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
	_, _ = s.DBInstance.Exec("DELETE FROM `app_meta` WHERE `expires_at` <= ?", nowUnix)
	_, err := s.DBInstance.Exec(
		"INSERT OR REPLACE INTO `app_meta` (`key`, `value`, `expires_at`) VALUES (?, ?, ?)",
		key, value, expiresAt,
	)
	return err
}

// GetDirCache returns the cached JSON listing for (scope, dirID) if non-expired.
func (s *Store) GetDirCache(scope, dirID string) ([]byte, bool, error) {
	if s == nil || s.DBInstance == nil || scope == "" || dirID == "" {
		return nil, false, nil
	}
	var raw string
	err := s.DBInstance.QueryRow(
		"SELECT `entries_json` FROM `fs_dir_cache` WHERE `scope` = ? AND `dir_id` = ? AND `expires_at` > ?",
		scope, dirID, time.Now().Unix(),
	).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	return []byte(raw), true, nil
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
	_, _ = s.DBInstance.Exec("DELETE FROM `fs_dir_cache` WHERE `expires_at` <= ?", nowUnix)
	_, err := s.DBInstance.Exec(
		"INSERT OR REPLACE INTO `fs_dir_cache` (`scope`, `dir_id`, `entries_json`, `expires_at`) VALUES (?, ?, ?, ?)",
		scope, dirID, string(entriesJSON), expiresAt,
	)
	return err
}

// DeleteDirCache removes cached directory listings for the given dirIDs within scope.
func (s *Store) DeleteDirCache(scope string, dirIDs ...string) error {
	if s == nil || s.DBInstance == nil || scope == "" || len(dirIDs) == 0 {
		return nil
	}
	for _, dirID := range dirIDs {
		if dirID == "" {
			continue
		}
		if _, err := s.DBInstance.Exec(
			"DELETE FROM `fs_dir_cache` WHERE `scope` = ? AND `dir_id` = ?",
			scope, dirID,
		); err != nil {
			return err
		}
	}
	return nil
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
func (s *Store) ListValidDirCache(scope string) ([][]byte, error) {
	if s == nil || s.DBInstance == nil || scope == "" {
		return nil, nil
	}
	rows, err := s.DBInstance.Query(
		"SELECT `entries_json` FROM `fs_dir_cache` WHERE `scope` = ? AND `expires_at` > ?",
		scope, time.Now().Unix(),
	)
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
