package cmd

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/deadblue/elevengo"
	"github.com/zhifengle/rss2cloud/cloudfs"
	"github.com/zhifengle/rss2cloud/p115"
	"github.com/zhifengle/rss2cloud/rsssite"
	"github.com/zhifengle/rss2cloud/store"
)

func resetGlobalFlags(t *testing.T) {
	t.Helper()
	globalJSON = false
	globalConfigPath = ""
	globalNonInteractive = false
	globalQuiet = false
	rssUrl = ""
	cookies = ""
	rssJsonPath = ""
	qrLogin = false
	clearTaskNum = 0
	fsCwd = ""
	fsRootID = ""
	fsSearchMvType = "all"
	fsSearchMvExt = ""
	fsFlattenDryRun = false
	fsFlattenKeepEmptyDirs = false
	historyLimit = 20
	historyName = ""
	historyFullName = false
	taskLimit = 50
	taskStatus = "all"
	taskFullName = false
	t.Cleanup(func() {
		globalJSON = false
		globalConfigPath = ""
		globalNonInteractive = false
		globalQuiet = false
		fsSearchMvType = "all"
		fsSearchMvExt = ""
		fsFlattenDryRun = false
		fsFlattenKeepEmptyDirs = false
		historyLimit = 20
		historyName = ""
		historyFullName = false
		taskLimit = 50
		taskStatus = "all"
		taskFullName = false
	})
}

func TestArgsWantJSON(t *testing.T) {
	cases := []struct {
		args []string
		want bool
	}{
		{[]string{"--unknown-flag", "--json"}, true},
		{[]string{"--json=true"}, true},
		{[]string{"--json", "--json=false"}, false},
		{[]string{"--", "--json"}, false},
		{[]string{"fs", "ls"}, false},
	}
	for _, tc := range cases {
		if got := argsWantJSON(tc.args); got != tc.want {
			t.Errorf("argsWantJSON(%v) = %v, want %v", tc.args, got, tc.want)
		}
	}
}

func TestUnknownFlagBeforeJSONReturnsEnvelopeExit2(t *testing.T) {
	resetGlobalFlags(t)
	var stdout, stderr bytes.Buffer
	code := executeWith([]string{"--unknown-flag", "--json"}, &stdout, &stderr)
	if code != ExitInvalidArgs {
		t.Fatalf("exit code = %d, want %d; stdout=%s stderr=%s", code, ExitInvalidArgs, stdout.String(), stderr.String())
	}
	var env jsonEnvelope
	if err := json.Unmarshal(stdout.Bytes(), &env); err != nil {
		t.Fatalf("stdout is not valid JSON: %v; raw=%q", err, stdout.String())
	}
	if env.OK || env.Error == nil || env.Error.Code != "INVALID_ARGS" {
		t.Fatalf("unexpected envelope: %+v", env)
	}
}

func TestClassifyErrorExitCodes(t *testing.T) {
	cases := []struct {
		name     string
		err      error
		wantExit int
		wantCode string
		wantRet  bool
	}{
		{"security_verification", &p115.SecurityVerificationError{Err: errors.New("911"), Hint: "verify in browser"}, ExitSecurityVerification, "SECURITY_VERIFICATION_REQUIRED", false},
		{"rate_limited", &p115.RateLimitError{Err: errors.New("429"), RetryAfterMs: 1500}, ExitRateLimited, "RATE_LIMITED", true},
		{"waf_timeout", &p115.RateLimitError{Err: errors.New("waf"), RetryAfterMs: 2000, IsWAF: true}, ExitRateLimited, "WAF_TIMEOUT", true},
		{"auth_required", cloudfs.ErrAuthRequired, ExitAuthError, "AUTH_REQUIRED", false},
		{"auth_expired", cloudfs.ErrAuthExpired, ExitAuthError, "AUTH_EXPIRED", false},
		{"session_kicked", cloudfs.ErrSessionKicked, ExitAuthError, "SESSION_KICKED", false},
		{"not_found", cloudfs.ErrNotFound, ExitConflict, "NOT_FOUND", false},
		{"not_dir", cloudfs.ErrNotDirectory, ExitConflict, "NOT_DIRECTORY", false},
		{"already_exists", cloudfs.ErrAlreadyExists, ExitConflict, "ALREADY_EXISTS", false},
		{"ambiguous", cloudfs.ErrAmbiguousPath, ExitConflict, "AMBIGUOUS_PATH", false},
		{"move_conflict", cloudfs.ErrMoveConflict, ExitConflict, "MOVE_CONFLICT", false},
		{"invalid_path", cloudfs.ErrInvalidPath, ExitInvalidArgs, "INVALID_PATH", false},
		{"invalid_name", cloudfs.ErrInvalidName, ExitInvalidArgs, "INVALID_NAME", false},
		{"invalid_filter", rsssite.ErrInvalidFilterRule, ExitInvalidArgs, "CONFIG_ERROR", false},
		{"non_interactive", errNonInteractiveShell, ExitInvalidArgs, "NON_INTERACTIVE_UNSUPPORTED", false},
		{"provider_failure", cloudfs.ErrProviderFailure, ExitGeneralError, "PROVIDER_FAILURE", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ce := classifyError(tc.err)
			if ce.ExitCode != tc.wantExit || ce.Code != tc.wantCode || ce.Retryable != tc.wantRet {
				t.Fatalf("got exit=%d code=%s retryable=%v; want exit=%d code=%s retryable=%v",
					ce.ExitCode, ce.Code, ce.Retryable, tc.wantExit, tc.wantCode, tc.wantRet)
			}
		})
	}

	// PartialError preserves applied items in details.partial.
	pe := &cloudfs.PartialError{
		Err:      cloudfs.ErrNotFound,
		FailedAt: "/missing.txt",
		Applied:  []cloudfs.Entry{{ID: "1", Name: "ok.txt", Type: cloudfs.EntryTypeFile}},
	}
	ce := classifyError(pe)
	if ce.ExitCode != ExitConflict {
		t.Fatalf("PartialError exit = %d, want %d", ce.ExitCode, ExitConflict)
	}
	partial, ok := ce.Details["partial"].(map[string]any)
	if !ok || partial["failed_at"] != "/missing.txt" {
		t.Fatalf("unexpected partial details: %#v", ce.Details)
	}
}

func TestTaskItemJSONMatchesElevengoFields(t *testing.T) {
	item := toTaskItemJSON(elevengo.OfflineTask{
		InfoHash: "abc123",
		Name:     "Episode 01",
		Size:     1024,
		Status:   2,
		Percent:  100,
		Url:      "magnet:?xt=urn:btih:abc123",
		FileId:   "999",
	})
	raw, err := json.Marshal(item)
	if err != nil {
		t.Fatalf("marshal failed: %v", err)
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatalf("unmarshal failed: %v", err)
	}
	if m["url"] != "magnet:?xt=urn:btih:abc123" {
		t.Fatalf("expected url field, got %#v", m)
	}
	if _, hasSaveDir := m["save_dir_id"]; hasSaveDir {
		t.Fatalf("unexpected save_dir_id field in task JSON: %#v", m)
	}
}

func TestHistoryCommandJSONWithExplicitConfig(t *testing.T) {
	resetGlobalFlags(t)
	tmpDir := t.TempDir()
	dbPath := filepath.Join(tmpDir, "test.sqlite")
	st, err := store.NewWithPath(dbPath)
	if err != nil {
		t.Fatalf("store.NewWithPath: %v", err)
	}
	if err := st.SaveMagnetItems(
		[]rsssite.MagnetItem{{Title: "Show 01", Magnet: "magnet:?xt=urn:btih:1111"}},
		"show-feed",
		"https://mikanani.me/RSS/Bangumi?bangumiId=1",
		[]string{"hash1"},
	); err != nil {
		t.Fatalf("SaveMagnetItems: %v", err)
	}
	if err := st.SaveMagnetItems(
		[]rsssite.MagnetItem{{Title: "Show 02", Magnet: "magnet:?xt=urn:btih:2222"}},
		"show-feed",
		"https://mikanani.me/RSS/Bangumi?bangumiId=1",
		[]string{"hash2"},
	); err != nil {
		t.Fatalf("SaveMagnetItems: %v", err)
	}
	_ = st.Close()

	cfgPath := filepath.Join(tmpDir, "custom.toml")
	cfgBody := fmt.Sprintf("[database]\npath = %q\n", dbPath)
	if err := os.WriteFile(cfgPath, []byte(cfgBody), 0644); err != nil {
		t.Fatalf("write custom.toml: %v", err)
	}

	var stdout, stderr bytes.Buffer
	code := executeWith([]string{"history", "--config", cfgPath, "-n", "1", "--json"}, &stdout, &stderr)
	if code != ExitOK {
		t.Fatalf("exit code = %d, want 0; stdout=%s stderr=%s", code, stdout.String(), stderr.String())
	}

	var env struct {
		OK      bool   `json:"ok"`
		Command string `json:"command"`
		Data    struct {
			Count     int               `json:"count"`
			Total     int               `json:"total"`
			Truncated bool              `json:"truncated"`
			Items     []historyItemJSON `json:"items"`
		} `json:"data"`
	}
	if err := json.Unmarshal(stdout.Bytes(), &env); err != nil {
		t.Fatalf("invalid JSON: %v; raw=%q", err, stdout.String())
	}
	if !env.OK || env.Command != "history" {
		t.Fatalf("unexpected envelope header: %+v", env)
	}
	if env.Data.Count != 1 || env.Data.Total != 2 || !env.Data.Truncated || len(env.Data.Items) != 1 {
		t.Fatalf("unexpected history meta: %+v", env.Data)
	}
	if env.Data.Items[0].Title != "Show 02" {
		t.Fatalf("expected newest item Show 02, got %+v", env.Data.Items[0])
	}
}

func TestFsShellNonInteractiveJSONReturnsExit2(t *testing.T) {
	resetGlobalFlags(t)
	var stdout, stderr bytes.Buffer
	code := executeWith([]string{"fs", "shell", "--non-interactive", "--json"}, &stdout, &stderr)
	if code != ExitInvalidArgs {
		t.Fatalf("exit code = %d, want %d; stdout=%s stderr=%s", code, ExitInvalidArgs, stdout.String(), stderr.String())
	}
	var env jsonEnvelope
	if err := json.Unmarshal(stdout.Bytes(), &env); err != nil {
		t.Fatalf("invalid JSON: %v; raw=%q", err, stdout.String())
	}
	if env.OK || env.Command != "fs.shell" || env.Error == nil || env.Error.Code != "NON_INTERACTIVE_UNSUPPORTED" {
		t.Fatalf("unexpected envelope: %+v", env)
	}
}

func TestFsSearchMvRejectsMutuallyExclusiveTypeAndExt(t *testing.T) {
	resetGlobalFlags(t)
	var stdout, stderr bytes.Buffer
	code := executeWith([]string{"fs", "search-mv", "/", "ep", "/anime", "--type", "4", "--ext", "mkv", "--json"}, &stdout, &stderr)
	if code != ExitInvalidArgs {
		t.Fatalf("exit code = %d, want %d; stdout=%s stderr=%s", code, ExitInvalidArgs, stdout.String(), stderr.String())
	}
	var env jsonEnvelope
	if err := json.Unmarshal(stdout.Bytes(), &env); err != nil {
		t.Fatalf("invalid JSON: %v; raw=%q", err, stdout.String())
	}
	if env.OK || env.Error == nil || env.Error.Code != "INVALID_ARGS" {
		t.Fatalf("unexpected envelope: %+v", env)
	}
}
