package store

import (
	"database/sql"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"sync"
	"time"

	_ "github.com/mattn/go-sqlite3"
	"github.com/zhifengle/rss2cloud/rsssite"
)

type Store struct {
	DBInstance    *sql.DB
	pruneMu       sync.Mutex
	lastMetaPrune time.Time
	lastDirPrune  time.Time
}

// New creates a new Store instance with the given database connection.
// If db is nil, it opens a SQLite database at the default path "db.sqlite".
// Deprecated: Use NewWithPath to specify a custom database path.
func New(db *sql.DB) *Store {
	if db == nil {
		store, err := NewWithPath("db.sqlite")
		if err != nil {
			panic(err)
		}
		return store
	}
	if err := initSchema(db); err != nil {
		panic(err)
	}
	if err := migrateSchema(db); err != nil {
		panic(err)
	}
	return &Store{
		DBInstance: db,
	}
}

// NewWithPath creates a new Store instance with a database at the specified path.
// If path is empty, it defaults to "db.sqlite".
func NewWithPath(path string) (*Store, error) {
	if path == "" {
		path = "db.sqlite"
	}
	if dir := filepath.Dir(path); dir != "." && dir != "" {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return nil, err
		}
	}
	db, err := sql.Open("sqlite3", path)
	if err != nil {
		return nil, err
	}
	if _, err := db.Exec("PRAGMA busy_timeout = 5000"); err != nil {
		_ = db.Close()
		return nil, err
	}
	_, _ = db.Exec("PRAGMA journal_mode = WAL")
	_, _ = db.Exec("PRAGMA synchronous = NORMAL")
	if err := initSchema(db); err != nil {
		_ = db.Close()
		return nil, err
	}
	if err := migrateSchema(db); err != nil {
		_ = db.Close()
		return nil, err
	}
	return &Store{
		DBInstance: db,
	}, nil
}

func initSchema(db *sql.DB) error {
	if _, err := db.Exec("CREATE TABLE if not exists `rss_items` (`id` INTEGER PRIMARY KEY AUTOINCREMENT, `link` VARCHAR(255), `title` VARCHAR(255), `guid` VARCHAR(255), `pubDate` DATETIME, `creator` VARCHAR(255), `summary` TEXT, `content` VARCHAR(255), `isoDate` DATETIME, `categories` VARCHAR(255), `contentSnippet` VARCHAR(255), `done` TINYINT(1) DEFAULT 0, `magnet` VARCHAR(255) NOT NULL, `createdAt` DATETIME NOT NULL, `updatedAt` DATETIME NOT NULL)"); err != nil {
		return err
	}
	if _, err := db.Exec("CREATE TABLE if not exists `sites_status` (`id` INTEGER PRIMARY KEY AUTOINCREMENT, `name` VARCHAR(255), `needLogin` TINYINT(1), `abnormalOp` TINYINT(1), `createdAt` DATETIME NOT NULL, `updatedAt` DATETIME NOT NULL)"); err != nil {
		return err
	}
	if _, err := db.Exec("CREATE TABLE if not exists `app_meta` (`key` TEXT PRIMARY KEY, `value` TEXT NOT NULL, `expires_at` INTEGER NOT NULL)"); err != nil {
		return err
	}
	if _, err := db.Exec("CREATE TABLE if not exists `fs_dir_cache` (`scope` TEXT NOT NULL, `dir_id` TEXT NOT NULL, `entries_json` TEXT NOT NULL, `updated_at_ms` INTEGER NOT NULL DEFAULT 0, `expires_at` INTEGER NOT NULL, PRIMARY KEY (`scope`, `dir_id`))"); err != nil {
		return err
	}
	return nil
}

// migrateSchema adds columns introduced after the initial schema to existing
// rss_items tables. Idempotent: skips columns that already exist.
func migrateSchema(db *sql.DB) error {
	cols, err := tableColumns(db, "rss_items")
	if err != nil {
		return err
	}
	additions := []struct {
		col string
		sql string
	}{
		{"configName", "ALTER TABLE `rss_items` ADD COLUMN `configName` VARCHAR(255)"},
		{"configUrl", "ALTER TABLE `rss_items` ADD COLUMN `configUrl` VARCHAR(255)"},
		{"taskHash", "ALTER TABLE `rss_items` ADD COLUMN `taskHash` VARCHAR(255)"},
	}
	for _, a := range additions {
		if cols[a.col] {
			continue
		}
		if _, err := db.Exec(a.sql); err != nil {
			return err
		}
	}
	dirCacheCols, err := tableColumns(db, "fs_dir_cache")
	if err != nil {
		return err
	}
	if len(dirCacheCols) > 0 && !dirCacheCols["updated_at_ms"] {
		if _, err := db.Exec("ALTER TABLE `fs_dir_cache` ADD COLUMN `updated_at_ms` INTEGER NOT NULL DEFAULT 0"); err != nil {
			return err
		}
	}
	return nil
}

// tableColumns returns the set of column names present in a table.
func tableColumns(db *sql.DB, table string) (map[string]bool, error) {
	rows, err := db.Query("PRAGMA table_info(`" + table + "`)")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	cols := make(map[string]bool)
	for rows.Next() {
		var cid, notNull, pk int
		var name, typ string
		var dflt any
		if err := rows.Scan(&cid, &name, &typ, &notNull, &dflt, &pk); err != nil {
			return nil, err
		}
		cols[name] = true
	}
	return cols, rows.Err()
}

// SaveMagnetItems records accepted magnet items with their RSS feed context
// and the non-empty 115 offline task hashes returned by OfflineAddUrl.
// Each item must have a corresponding hash.
func (s *Store) SaveMagnetItems(items []rsssite.MagnetItem, configName, configUrl string, hashes []string) error {
	if len(items) == 0 {
		return nil
	}
	if len(hashes) != len(items) {
		return fmt.Errorf("magnet item/hash count mismatch: %d items, %d hashes", len(items), len(hashes))
	}
	for i, hash := range hashes {
		if hash == "" {
			return fmt.Errorf("magnet item %d has an empty task hash", i)
		}
	}
	tx, err := s.DBInstance.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	now := time.Now()
	for i, item := range items {
		stmt := "INSERT INTO rss_items (`link`,`title`,`content`,`magnet`,`configName`,`configUrl`,`taskHash`,`done`,`createdAt`,`updatedAt`) VALUES (?,?,?,?,?,?,?,?,?,?)"
		_, err := tx.Exec(stmt, item.Link, item.Title, item.Content, item.Magnet, configName, configUrl, hashes[i], 0, now, now)
		if err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Store) HasItem(magnet string) bool {
	var count int
	s.DBInstance.QueryRow("SELECT count(*) AS num FROM rss_items WHERE magnet = ?", magnet).Scan(&count)
	return count > 0
}

// @TODO 替换 HasItem. 注意目前 magnet 存的长度是 VARCHAR(255)。有tracker的长URI会存不了.
func (s *Store) HasMagnetByXt(magnet string) bool {
	var count int
	u, err := url.Parse(magnet)
	if err != nil {
		return false
	}
	params := u.Query()
	xt := params.Get("xt")
	s.DBInstance.QueryRow("SELECT count(*) AS num FROM rss_items WHERE magnet LIKE ?", "%"+xt+"%").Scan(&count)
	return count > 0
}

// HistoryItem is a single submission record from the rss_items table.
type HistoryItem struct {
	ID         int64
	Title      string
	ConfigName string
	ConfigUrl  string
	CreatedAt  time.Time
	TaskHash   string
}

// ListHistoryWithFilter returns the most recent submission records matching
// optional feed name (exact) and title keyword (case-insensitive substring),
// along with the total matching count and whether the result was truncated.
func (s *Store) ListHistoryWithFilter(limit int, name, query string) ([]HistoryItem, int, bool, error) {
	if limit <= 0 {
		limit = 20
	}
	where := ""
	var filterArgs []any
	if name != "" {
		where += " AND configName = ?"
		filterArgs = append(filterArgs, name)
	}
	if query != "" {
		where += " AND LOWER(COALESCE(title,'')) LIKE LOWER(?)"
		filterArgs = append(filterArgs, "%"+query+"%")
	}
	if where != "" {
		where = " WHERE" + where[len(" AND"):]
	}
	countQuery := "SELECT COUNT(*) FROM rss_items" + where
	var total int
	if err := s.DBInstance.QueryRow(countQuery, filterArgs...).Scan(&total); err != nil {
		return nil, 0, false, err
	}
	sqlQuery := "SELECT id, COALESCE(title,''), COALESCE(configName,''), COALESCE(configUrl,''), createdAt, COALESCE(taskHash,'') FROM rss_items" + where + " ORDER BY id DESC LIMIT ?"
	args := append(append([]any(nil), filterArgs...), limit)
	rows, err := s.DBInstance.Query(sqlQuery, args...)
	if err != nil {
		return nil, 0, false, err
	}
	defer rows.Close()
	var items []HistoryItem
	for rows.Next() {
		var h HistoryItem
		if err := rows.Scan(&h.ID, &h.Title, &h.ConfigName, &h.ConfigUrl, &h.CreatedAt, &h.TaskHash); err != nil {
			return nil, 0, false, err
		}
		items = append(items, h)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, false, err
	}
	return items, total, total > len(items), nil
}

// ListHistoryWithMeta returns the most recent submission records along with the
// total matching count and whether the result was truncated by limit.
func (s *Store) ListHistoryWithMeta(limit int, name string) ([]HistoryItem, int, bool, error) {
	return s.ListHistoryWithFilter(limit, name, "")
}

// ListHistory returns the most recent submission records, newest first.
// A non-empty name filters by RSS feed config name. limit <= 0 defaults to 20.
func (s *Store) ListHistory(limit int, name string) ([]HistoryItem, error) {
	items, _, _, err := s.ListHistoryWithMeta(limit, name)
	return items, err
}

func (s *Store) Close() error {
	return s.DBInstance.Close()
}
