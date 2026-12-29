package cmd

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zhifengle/rss2cloud/cloudfs"
	"github.com/zhifengle/rss2cloud/config"
	"github.com/zhifengle/rss2cloud/rsssite"
	"github.com/zhifengle/rss2cloud/store"
)

func resetB1Flags(t *testing.T) {
	t.Helper()
	resetGlobalFlags(t)
	statusLocal = false
	statusShowConfig = false
	authImportStdin = false
	authImportVerify = false
	rssListSite = ""
	rssTargetName = ""
	rssTargetAll = false
	rssRunDryRun = false
	linkUrl = ""
	cid = ""
	magnetDir = ""
	savepath = ""
	textFile = ""
	magnetStdin = false
	magnetDryRun = false
	taskDeleteFiles = false
	taskDeleteYes = false
	clearTaskNum = 0
	if f := rootCmd.Flags().Lookup("clear-task-type"); f != nil {
		f.Changed = false
	}
	taskLimit = 50
	historyLimit = 20
	taskClearType = ""
	taskClearDryRun = false
	taskClearYes = false
	historyQuery = ""
	fsSearchType = "all"
	fsSearchExt = ""
	fsSearchIncludeDirs = false
	fsSearchLimit = 0
	fsLsDirsOnly = false
	fsLsFilesOnly = false
	fsLsSort = ""
	fsLsLimit = 0
	fsMkdirParents = false
	fsCacheTTL = cloudfs.DefaultListCacheTTL
	fsRenameMapFile = ""
	fsRenameStdin = false
	fsRenameDryRun = false
	fsRenameSaveRollback = ""
	fsMvDryRun = false
	fsRmDryRun = false
	activeIn = os.Stdin
	t.Cleanup(func() {
		statusLocal = false
		statusShowConfig = false
		authImportStdin = false
		authImportVerify = false
		rssListSite = ""
		rssTargetName = ""
		rssTargetAll = false
		rssRunDryRun = false
		linkUrl = ""
		cid = ""
		magnetDir = ""
		savepath = ""
		textFile = ""
		magnetStdin = false
		magnetDryRun = false
		taskDeleteFiles = false
		taskDeleteYes = false
		clearTaskNum = 0
		if f := rootCmd.Flags().Lookup("clear-task-type"); f != nil {
			f.Changed = false
		}
		taskLimit = 50
		historyLimit = 20
		taskClearType = ""
		taskClearDryRun = false
		taskClearYes = false
		historyQuery = ""
		fsSearchType = "all"
		fsSearchExt = ""
		fsSearchIncludeDirs = false
		fsSearchLimit = 0
		fsLsDirsOnly = false
		fsLsFilesOnly = false
		fsLsSort = ""
		fsLsLimit = 0
		fsMkdirParents = false
		fsCacheTTL = cloudfs.DefaultListCacheTTL
		fsRenameMapFile = ""
		fsRenameStdin = false
		fsRenameDryRun = false
		fsRenameSaveRollback = ""
		fsMvDryRun = false
		fsRmDryRun = false
		activeIn = os.Stdin
	})
}

func TestStatusLocalAndShowConfigMaskSecrets(t *testing.T) {
	resetB1Flags(t)
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "test.sqlite")
	cfgPath := filepath.Join(dir, "config.toml")
	content := fmt.Sprintf(`
[auth]
cookies = "UID=98765432_A1; CID=supersecretcid; SEID=supersecretseid"

[database]
path = %q

[proxy]
http = "http://proxyuser:proxypass@proxy.local:8080"

[[rss]]
site = "mikanani.me"
name = "frieren"
url = "https://mikanani.me/RSS/Bangumi?bangumiId=1&token=rsssecret99"

[sites."mikanani.me"]
https_agent = true
[sites."mikanani.me".headers]
Cookie = "secret_site_cookie"
User-Agent = "rss2cloud-test"
`, dbPath)
	if err := os.WriteFile(cfgPath, []byte(content), 0644); err != nil {
		t.Fatalf("write config.toml: %v", err)
	}

	var stdout, stderr bytes.Buffer
	code := executeWith([]string{"status", "--local", "--config", cfgPath, "--json"}, &stdout, &stderr)
	if code != ExitOK {
		t.Fatalf("status --local exit=%d stdout=%s stderr=%s", code, stdout.String(), stderr.String())
	}
	if strings.Contains(stdout.String(), "supersecretcid") || strings.Contains(stdout.String(), "supersecretseid") || strings.Contains(stdout.String(), "proxypass") || strings.Contains(stdout.String(), "proxyuser") {
		t.Fatalf("status --local leaked plaintext secret: %s", stdout.String())
	}
	if !strings.Contains(stdout.String(), "proxy.local:8080") {
		t.Fatalf("status --local dropped proxy host: %s", stdout.String())
	}

	stdout.Reset()
	stderr.Reset()
	code = executeWith([]string{"status", "--local", "--show-config", "--config", cfgPath, "--json"}, &stdout, &stderr)
	if code != ExitOK {
		t.Fatalf("status --show-config exit=%d stdout=%s stderr=%s", code, stdout.String(), stderr.String())
	}
	if strings.Contains(stdout.String(), "supersecretcid") || strings.Contains(stdout.String(), "secret_site_cookie") || strings.Contains(stdout.String(), "proxypass") || strings.Contains(stdout.String(), "rsssecret99") {
		t.Fatalf("status --show-config leaked plaintext secrets: %s", stdout.String())
	}
	if !strings.Contains(stdout.String(), "rss2cloud-test") || !strings.Contains(stdout.String(), "bangumiId=1") || !strings.Contains(stdout.String(), "proxy.local:8080") {
		t.Fatalf("status --show-config dropped non-sensitive fields: %s", stdout.String())
	}

	// Text mode also masks proxy credentials.
	stdout.Reset()
	stderr.Reset()
	code = executeWith([]string{"status", "--local", "--config", cfgPath}, &stdout, &stderr)
	if code != ExitOK {
		t.Fatalf("status --local text exit=%d stdout=%s stderr=%s", code, stdout.String(), stderr.String())
	}
	if strings.Contains(stdout.String(), "proxypass") || strings.Contains(stdout.String(), "proxyuser") {
		t.Fatalf("status --local text leaked proxy credentials: %s", stdout.String())
	}
	if !strings.Contains(stdout.String(), "proxy.local:8080") {
		t.Fatalf("status --local text dropped proxy host: %s", stdout.String())
	}
}

func TestAuthImportStdinSuccessAndInlineConflict(t *testing.T) {
	resetB1Flags(t)
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.toml")
	if err := os.WriteFile(cfgPath, []byte("[auth]\ncookies_file = \"115.cookies\"\n"), 0644); err != nil {
		t.Fatalf("write config.toml: %v", err)
	}

	rawCookie := "UID=123456_A1; CID=abcdef123; SEID=9988776655"
	activeIn = strings.NewReader(rawCookie)
	var stdout, stderr bytes.Buffer
	code := executeWith([]string{"auth", "import", "--stdin", "--config", cfgPath, "--json"}, &stdout, &stderr)
	if code != ExitOK {
		t.Fatalf("auth import exit=%d stdout=%s stderr=%s", code, stdout.String(), stderr.String())
	}
	if strings.Contains(stdout.String(), "abcdef123") || strings.Contains(stdout.String(), "9988776655") {
		t.Fatalf("auth import leaked plaintext cookie: %s", stdout.String())
	}
	saved, err := os.ReadFile(filepath.Join(dir, "115.cookies"))
	if err != nil || string(saved) != rawCookie {
		t.Fatalf("saved cookies mismatch: %q err=%v", string(saved), err)
	}

	// Missing required key -> exit 2.
	resetB1Flags(t)
	activeIn = strings.NewReader("UID=123456_A1")
	stdout.Reset()
	stderr.Reset()
	code = executeWith([]string{"auth", "import", "--stdin", "--config", cfgPath, "--json"}, &stdout, &stderr)
	if code != ExitInvalidArgs {
		t.Fatalf("missing keys exit=%d want=2 stdout=%s", code, stdout.String())
	}

	// Inline auth.cookies conflict in non-interactive mode -> exit 2 CONFIG_ERROR.
	resetB1Flags(t)
	inlineCfg := filepath.Join(dir, "inline.toml")
	if err := os.WriteFile(inlineCfg, []byte("[auth]\ncookies = \"UID=1_A1; CID=2; SEID=3\"\n"), 0644); err != nil {
		t.Fatalf("write inline.toml: %v", err)
	}
	activeIn = strings.NewReader(rawCookie)
	stdout.Reset()
	stderr.Reset()
	code = executeWith([]string{"auth", "import", "--stdin", "--non-interactive", "--config", inlineCfg, "--json"}, &stdout, &stderr)
	if code != ExitInvalidArgs || !strings.Contains(stdout.String(), "CONFIG_ERROR") {
		t.Fatalf("inline conflict exit=%d stdout=%s", code, stdout.String())
	}

	// Inline auth.cookies conflict must also be rejected without --non-interactive.
	resetB1Flags(t)
	activeIn = strings.NewReader(rawCookie)
	stdout.Reset()
	stderr.Reset()
	code = executeWith([]string{"auth", "import", "--stdin", "--config", inlineCfg, "--json"}, &stdout, &stderr)
	if code != ExitInvalidArgs || !strings.Contains(stdout.String(), "CONFIG_ERROR") {
		t.Fatalf("inline conflict without non-interactive exit=%d stdout=%s", code, stdout.String())
	}
}

func TestTaskSafetyGatesAndDryRun(t *testing.T) {
	resetB1Flags(t)
	var stdout, stderr bytes.Buffer
	code := executeWith([]string{"task", "clear", "--type", "done-and-delete", "--non-interactive", "--json"}, &stdout, &stderr)
	if code != ExitInvalidArgs || !strings.Contains(stdout.String(), "CONFIRMATION_REQUIRED") {
		t.Fatalf("expected CONFIRMATION_REQUIRED exit 2, got %d stdout=%s", code, stdout.String())
	}

	resetB1Flags(t)
	stdout.Reset()
	stderr.Reset()
	code = executeWith([]string{"task", "clear", "--type", "done-and-delete", "--dry-run", "--non-interactive", "--json"}, &stdout, &stderr)
	if code != ExitOK || !strings.Contains(stdout.String(), `"dry_run": true`) {
		t.Fatalf("expected dry-run exit 0, got %d stdout=%s", code, stdout.String())
	}

	resetB1Flags(t)
	stdout.Reset()
	stderr.Reset()
	code = executeWith([]string{"task", "delete", "hash1", "--delete-files", "--non-interactive", "--json"}, &stdout, &stderr)
	if code != ExitInvalidArgs || !strings.Contains(stdout.String(), "CONFIRMATION_REQUIRED") {
		t.Fatalf("expected delete --delete-files gate exit 2, got %d stdout=%s", code, stdout.String())
	}
}

func TestMagnetArgsStdinDryRunAndMutex(t *testing.T) {
	resetB1Flags(t)
	var stdout, stderr bytes.Buffer
	code := executeWith([]string{"magnet", "magnet:?xt=urn:btih:a", "--cid", "1", "--dir", "/anime", "--json"}, &stdout, &stderr)
	if code != ExitInvalidArgs || !strings.Contains(stdout.String(), "INVALID_ARGS") {
		t.Fatalf("expected cid/dir conflict exit 2, got %d stdout=%s", code, stdout.String())
	}

	resetB1Flags(t)
	activeIn = strings.NewReader("magnet:?xt=urn:btih:b\n\nmagnet:?xt=urn:btih:c\n")
	stdout.Reset()
	stderr.Reset()
	code = executeWith([]string{"magnet", "magnet:?xt=urn:btih:a", "--stdin", "--cid", "123", "--dry-run", "--json"}, &stdout, &stderr)
	if code != ExitOK {
		t.Fatalf("magnet dry-run exit=%d stdout=%s stderr=%s", code, stdout.String(), stderr.String())
	}
	if !strings.Contains(stdout.String(), `"requested": 3`) {
		t.Fatalf("expected requested=3, got %s", stdout.String())
	}
}

func TestHistoryQueryFilterAndRSSList(t *testing.T) {
	resetB1Flags(t)
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "h.sqlite")
	st, err := store.NewWithPath(dbPath)
	if err != nil {
		t.Fatalf("NewWithPath: %v", err)
	}
	if err := st.SaveMagnetItems([]rsssite.MagnetItem{
		{Title: "Frieren 01", Magnet: "magnet:?xt=urn:btih:1"},
		{Title: "Other 01", Magnet: "magnet:?xt=urn:btih:2"},
	}, "anime", "https://mikanani.me/RSS/Bangumi?bangumiId=1", []string{"h1", "h2"}); err != nil {
		t.Fatalf("SaveMagnetItems: %v", err)
	}
	_ = st.Close()

	cfgPath := filepath.Join(dir, "c.toml")
	cfg := fmt.Sprintf("[database]\npath = %q\n\n[[rss]]\nsite = \"mikanani.me\"\nname = \"anime\"\nurl = \"https://mikanani.me/RSS/Bangumi?bangumiId=1\"\n", dbPath)
	if err := os.WriteFile(cfgPath, []byte(cfg), 0644); err != nil {
		t.Fatalf("write c.toml: %v", err)
	}

	var stdout, stderr bytes.Buffer
	code := executeWith([]string{"history", "--config", cfgPath, "--query", "frieren", "--json"}, &stdout, &stderr)
	if code != ExitOK {
		t.Fatalf("history --query exit=%d stdout=%s stderr=%s", code, stdout.String(), stderr.String())
	}
	if !strings.Contains(stdout.String(), `"total": 1`) || !strings.Contains(stdout.String(), "Frieren 01") {
		t.Fatalf("unexpected history --query output: %s", stdout.String())
	}

	resetB1Flags(t)
	stdout.Reset()
	stderr.Reset()
	code = executeWith([]string{"rss", "list", "--config", cfgPath, "--site", "mikanani.me", "--json"}, &stdout, &stderr)
	if code != ExitOK || !strings.Contains(stdout.String(), `"count": 1`) {
		t.Fatalf("rss list exit=%d stdout=%s", code, stdout.String())
	}
}

func TestParseFileTypeFilterAndSortHelpers(t *testing.T) {
	id, name, err := parseFileTypeFlag("book")
	if err != nil || id != 7 || name != "book" {
		t.Fatalf("parseFileTypeFlag(book) = (%d, %q, %v)", id, name, err)
	}
	if _, _, err := parseFileTypeFlag("9"); err == nil {
		t.Fatal("expected error for type 9")
	}

	entries := []cloudfs.Entry{
		{ID: "1", Name: "b.mkv", Type: cloudfs.EntryTypeFile, Size: 50},
		{ID: "2", Name: "dir", Type: cloudfs.EntryTypeDirectory, Size: 0},
		{ID: "3", Name: "a.mkv", Type: cloudfs.EntryTypeFile, Size: 200},
	}
	files, total, trunc, err := filterAndSortEntries(entries, false, true, "size", 1)
	if err != nil || total != 2 || !trunc || len(files) != 1 || files[0].Name != "a.mkv" {
		t.Fatalf("unexpected filterAndSortEntries: files=%+v total=%d trunc=%v err=%v", files, total, trunc, err)
	}
	if _, _, _, err := filterAndSortEntries(entries, true, true, "", 0); err == nil {
		t.Fatal("expected mutex error for dirs-only + files-only")
	}

	arr, err := parseBatchRenameInputs([]byte(`[{"path":"/a","new_name":"b"}]`))
	if err != nil || len(arr) != 1 || arr[0].Path != "/a" {
		t.Fatalf("unexpected array parse: %+v err=%v", arr, err)
	}
	mp, err := parseBatchRenameInputs([]byte(`{"2":"b","1":"a"}`))
	if err != nil || len(mp) != 2 || mp[0].ID != "1" {
		t.Fatalf("unexpected map parse: %+v err=%v", mp, err)
	}
}

func TestParseBatchRenameInputsIDPrefix(t *testing.T) {
	arr, err := parseBatchRenameInputs([]byte(`[{"id":"id:42","new_name":"renamed.mkv"}]`))
	if err != nil || len(arr) != 1 || arr[0].ID != "42" || arr[0].NewName != "renamed.mkv" {
		t.Fatalf("unexpected prefixed array parse: %+v err=%v", arr, err)
	}

	mp, err := parseBatchRenameInputs([]byte(`{"id:2":"b","1":"a"}`))
	if err != nil || len(mp) != 2 {
		t.Fatalf("unexpected prefixed map parse: %+v err=%v", mp, err)
	}
	if mp[0].ID != "1" || mp[0].NewName != "a" || mp[1].ID != "2" || mp[1].NewName != "b" {
		t.Fatalf("unexpected prefixed map normalized entries: %+v", mp)
	}

	invalidCases := []struct {
		name  string
		input string
	}{
		{"array_empty_prefix", `[{"id":"id:","new_name":"a"}]`},
		{"array_non_digit_prefix", `[{"id":"id:abc","new_name":"a"}]`},
		{"map_empty_prefix", `{"id:":"a"}`},
		{"map_non_digit_prefix", `{"id:abc":"a"}`},
	}
	for _, tc := range invalidCases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := parseBatchRenameInputs([]byte(tc.input))
			var ce *cliError
			if !errors.As(err, &ce) || ce.ExitCode != ExitInvalidArgs {
				t.Fatalf("input=%s got err=%v, want cliError exit=%d", tc.input, err, ExitInvalidArgs)
			}
		})
	}
}

func TestFsSearchRejectsInvalidAndMutexFlags(t *testing.T) {
	resetB1Flags(t)
	var stdout, stderr bytes.Buffer
	code := executeWith([]string{"fs", "search", "/", "ep", "--type", "video", "--ext", "mkv", "--json"}, &stdout, &stderr)
	if code != ExitInvalidArgs {
		t.Fatalf("exit=%d want=2 stdout=%s", code, stdout.String())
	}
	var env jsonEnvelope
	if err := json.Unmarshal(stdout.Bytes(), &env); err != nil || env.OK {
		t.Fatalf("unexpected envelope: %+v err=%v", env, err)
	}
}

func TestStatusDoesNotCreateDatabaseParent(t *testing.T) {
	resetB1Flags(t)
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "missing-parent", "nested", "test.sqlite")
	cfgPath := filepath.Join(dir, "config.toml")
	content := fmt.Sprintf("[database]\npath = %q\n", dbPath)
	if err := os.WriteFile(cfgPath, []byte(content), 0644); err != nil {
		t.Fatalf("write config.toml: %v", err)
	}

	var stdout, stderr bytes.Buffer
	code := executeWith([]string{"status", "--local", "--config", cfgPath, "--json"}, &stdout, &stderr)
	if code != ExitOK {
		t.Fatalf("status --local exit=%d stdout=%s stderr=%s", code, stdout.String(), stderr.String())
	}
	if _, err := os.Stat(filepath.Dir(dbPath)); !os.IsNotExist(err) {
		t.Fatalf("status --local created non-existent database parent %s (err=%v)", filepath.Dir(dbPath), err)
	}
	if !strings.Contains(stdout.String(), `"writable": true`) {
		t.Fatalf("expected writable=true for non-existent db under existing ancestor, got %s", stdout.String())
	}
}

func TestRemovedCommandsReturnExit2(t *testing.T) {
	cases := [][]string{
		{"doctor", "--json"},
		{"quota", "--json"},
		{"config", "show", "--json"},
		{"auth", "status", "--json"},
		{"rss", "preview", "--json"},
		{"fs", "pwd", "--json"},
		{"fs", "batch-rename", "--json"},
		{"fs", "search-mv", "/", "ep", "/anime", "--json"},
		{"fs", "star", "list", "--json"},
		{"fs", "label", "list", "--json"},
	}
	for _, args := range cases {
		t.Run(strings.Join(args[:len(args)-1], "_"), func(t *testing.T) {
			resetB1Flags(t)
			var stdout, stderr bytes.Buffer
			code := executeWith(args, &stdout, &stderr)
			if code != ExitInvalidArgs {
				t.Fatalf("%v exit=%d want=2 stdout=%s stderr=%s", args, code, stdout.String(), stderr.String())
			}
		})
	}
}

func TestFsRenameBatchRejectsPositionalAndMissingInput(t *testing.T) {
	resetB1Flags(t)
	var stdout, stderr bytes.Buffer
	code := executeWith([]string{"fs", "rename", "/a", "b", "--stdin", "--json"}, &stdout, &stderr)
	if code != ExitInvalidArgs || !strings.Contains(stdout.String(), "INVALID_ARGS") {
		t.Fatalf("expected INVALID_ARGS exit 2, got %d stdout=%s", code, stdout.String())
	}
	resetB1Flags(t)
	stdout.Reset()
	stderr.Reset()
	code = executeWith([]string{"fs", "rename", "only-one", "--json"}, &stdout, &stderr)
	if code != ExitInvalidArgs || !strings.Contains(stdout.String(), "INVALID_ARGS") {
		t.Fatalf("expected INVALID_ARGS exit 2, got %d stdout=%s", code, stdout.String())
	}
}

func TestSelectRSSFeedsMatchesNormalizedURL(t *testing.T) {
	cfg := &config.Config{
		RSS: map[string][]config.RssConfig{
			"mikanani.me": {
				{
					Name:     "frieren",
					Url:      "https://mikanani.me/RSS/Bangumi/?bangumiId=1&order=date-desc",
					SavePath: "/anime",
				},
			},
		},
	}
	feeds, err := selectRSSFeeds(cfg, []string{"https://mikanani.me/RSS/Bangumi?order=date-desc&bangumiId=1"}, "", false)
	if err != nil {
		t.Fatalf("selectRSSFeeds: %v", err)
	}
	if len(feeds) != 1 || feeds[0].Name != "frieren" || feeds[0].SavePath != "/anime" {
		t.Fatalf("expected normalized URL match, got %+v", feeds)
	}
}

func TestTaskDestructiveGatesWithoutNonInteractiveFlag(t *testing.T) {
	cases := []struct {
		name string
		args []string
	}{
		{"clear_done_and_delete", []string{"task", "clear", "--type", "done-and-delete", "--json"}},
		{"delete_with_files", []string{"task", "delete", "hash1", "--delete-files", "--json"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			resetB1Flags(t)
			var stdout, stderr bytes.Buffer
			code := executeWith(tc.args, &stdout, &stderr)
			if code != ExitInvalidArgs || !strings.Contains(stdout.String(), "CONFIRMATION_REQUIRED") {
				t.Fatalf("expected CONFIRMATION_REQUIRED exit 2, got %d stdout=%s stderr=%s", code, stdout.String(), stderr.String())
			}
		})
	}
}

func TestLegacyClearTaskTypeDestructiveGate(t *testing.T) {
	resetB1Flags(t)
	var stdout, stderr bytes.Buffer
	code := executeWith([]string{"--clear-task-type", "5", "--non-interactive", "--json"}, &stdout, &stderr)
	if code != ExitInvalidArgs || !strings.Contains(stdout.String(), "CONFIRMATION_REQUIRED") {
		t.Fatalf("expected CONFIRMATION_REQUIRED exit 2, got %d stdout=%s stderr=%s", code, stdout.String(), stderr.String())
	}
}

func TestLegacyClearTaskTypeRejectsZeroAndNegative(t *testing.T) {
	cases := []string{"0", "-1"}
	for _, val := range cases {
		t.Run("val_"+val, func(t *testing.T) {
			resetB1Flags(t)
			var stdout, stderr bytes.Buffer
			code := executeWith([]string{"--clear-task-type", val, "--json"}, &stdout, &stderr)
			if code != ExitInvalidArgs || !strings.Contains(stdout.String(), "INVALID_ARGS") {
				t.Fatalf("--clear-task-type %s expected INVALID_ARGS exit 2, got %d stdout=%s stderr=%s", val, code, stdout.String(), stderr.String())
			}
		})
	}
}

func TestTaskAndHistoryRejectNegativeLimit(t *testing.T) {
	cases := []struct {
		name string
		args []string
	}{
		{"task_list", []string{"task", "list", "-n", "-1", "--json"}},
		{"history", []string{"history", "-n", "-1", "--json"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			resetB1Flags(t)
			var stdout, stderr bytes.Buffer
			code := executeWith(tc.args, &stdout, &stderr)
			if code != ExitInvalidArgs || !strings.Contains(stdout.String(), "INVALID_ARGS") {
				t.Fatalf("%s expected INVALID_ARGS exit 2, got %d stdout=%s stderr=%s", tc.name, code, stdout.String(), stderr.String())
			}
		})
	}
}

func TestHistoryDoesNotCreateMissingDatabase(t *testing.T) {
	resetB1Flags(t)
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "missing.sqlite")
	cfgPath := filepath.Join(dir, "config.toml")
	content := fmt.Sprintf("[database]\npath = %q\n", dbPath)
	if err := os.WriteFile(cfgPath, []byte(content), 0644); err != nil {
		t.Fatalf("write config.toml: %v", err)
	}

	var stdout, stderr bytes.Buffer
	code := executeWith([]string{"history", "--config", cfgPath, "--json"}, &stdout, &stderr)
	if code != ExitOK {
		t.Fatalf("history exit=%d stdout=%s stderr=%s", code, stdout.String(), stderr.String())
	}
	var env jsonEnvelope
	if err := json.Unmarshal(stdout.Bytes(), &env); err != nil {
		t.Fatalf("invalid JSON: %v raw=%q", err, stdout.String())
	}
	if !env.OK {
		t.Fatalf("expected ok=true, got %+v", env)
	}
	data, ok := env.Data.(map[string]any)
	if !ok {
		t.Fatalf("expected map data, got %T", env.Data)
	}
	if count, _ := data["count"].(float64); count != 0 {
		t.Fatalf("count = %v, want 0", data["count"])
	}
	if items, _ := data["items"].([]any); items == nil || len(items) != 0 {
		t.Fatalf("items = %#v, want empty slice", data["items"])
	}
	if _, err := os.Stat(dbPath); !os.IsNotExist(err) {
		t.Fatalf("history created missing database %s (err=%v)", dbPath, err)
	}
}
