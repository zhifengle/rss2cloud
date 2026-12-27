package cmd

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zhifengle/rss2cloud/cloudfs"
	"github.com/zhifengle/rss2cloud/rsssite"
	"github.com/zhifengle/rss2cloud/store"
)

func resetB1Flags(t *testing.T) {
	t.Helper()
	resetGlobalFlags(t)
	doctorCheckAuth = false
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
	fsBatchRenameMapFile = ""
	fsBatchRenameStdin = false
	fsBatchRenameDryRun = false
	fsBatchRenameSaveRollback = ""
	fsMvDryRun = false
	fsRmDryRun = false
	fsSearchMvDryRun = false
	activeIn = os.Stdin
	t.Cleanup(func() {
		doctorCheckAuth = false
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
		fsBatchRenameMapFile = ""
		fsBatchRenameStdin = false
		fsBatchRenameDryRun = false
		fsBatchRenameSaveRollback = ""
		fsMvDryRun = false
		fsRmDryRun = false
		fsSearchMvDryRun = false
		activeIn = os.Stdin
	})
}

func TestDoctorAndConfigShowMaskSecrets(t *testing.T) {
	resetB1Flags(t)
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "test.sqlite")
	cfgPath := filepath.Join(dir, "config.toml")
	content := fmt.Sprintf(`
[auth]
cookies = "UID=98765432_A1; CID=supersecretcid; SEID=supersecretseid"

[database]
path = %q

[[rss]]
site = "mikanani.me"
name = "frieren"
url = "https://mikanani.me/RSS/Bangumi?bangumiId=1"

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
	code := executeWith([]string{"doctor", "--config", cfgPath, "--json"}, &stdout, &stderr)
	if code != ExitOK {
		t.Fatalf("doctor exit=%d stdout=%s stderr=%s", code, stdout.String(), stderr.String())
	}
	if strings.Contains(stdout.String(), "supersecretcid") || strings.Contains(stdout.String(), "supersecretseid") {
		t.Fatalf("doctor leaked plaintext cookie: %s", stdout.String())
	}

	stdout.Reset()
	stderr.Reset()
	code = executeWith([]string{"config", "show", "--config", cfgPath, "--json"}, &stdout, &stderr)
	if code != ExitOK {
		t.Fatalf("config show exit=%d stdout=%s stderr=%s", code, stdout.String(), stderr.String())
	}
	if strings.Contains(stdout.String(), "supersecretcid") || strings.Contains(stdout.String(), "secret_site_cookie") {
		t.Fatalf("config show leaked plaintext secrets: %s", stdout.String())
	}
	if !strings.Contains(stdout.String(), "rss2cloud-test") {
		t.Fatalf("config show dropped non-sensitive header: %s", stdout.String())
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
