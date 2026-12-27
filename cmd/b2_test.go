package cmd

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zhifengle/rss2cloud/cloudfs"
)

func resetB2Flags(t *testing.T) {
	t.Helper()
	resetB1Flags(t)
	fsStarListLimit = 0
	fsLabelColor = "blank"
	fsLabelTagClear = false
	fsLabelFilesLimit = 0
	fsLinkKind = "download"
	fsLinkIncludeCookie = false
	fsUploadTo = ""
	fsUploadName = ""
	t.Cleanup(func() {
		fsStarListLimit = 0
		fsLabelColor = "blank"
		fsLabelTagClear = false
		fsLabelFilesLimit = 0
		fsLinkKind = "download"
		fsLinkIncludeCookie = false
		fsUploadTo = ""
		fsUploadName = ""
	})
}

func TestSanitizeLinkResultMasksCookieByDefault(t *testing.T) {
	res := cloudfs.LinkResult{
		Kind: cloudfs.LinkKindDownload,
		URL:  "https://cdn.example.com/file.mkv",
		Headers: map[string]string{
			"User-Agent": "rss2cloud-ua",
			"Cookie":     "UID=supersecret; SEID=hidden",
		},
		RequiresCookie: true,
		FileName:       "file.mkv",
		FileSize:       1024,
	}

	masked := sanitizeLinkResult(res, false)
	if masked["requires_cookie"] != true || masked["cookie_included"] != false {
		t.Fatalf("unexpected cookie flags: %+v", masked)
	}
	headers := masked["headers"].(map[string]string)
	if _, hasCookie := headers["Cookie"]; hasCookie {
		t.Fatalf("cookie leaked in default mode: %+v", headers)
	}
	if headers["User-Agent"] != "rss2cloud-ua" {
		t.Fatalf("User-Agent dropped: %+v", headers)
	}

	withCookie := sanitizeLinkResult(res, true)
	if withCookie["cookie_included"] != true {
		t.Fatalf("expected cookie_included=true, got %+v", withCookie)
	}
	if withCookie["headers"].(map[string]string)["Cookie"] == "" {
		t.Fatal("expected Cookie header when includeCookie=true")
	}

	img := sanitizeLinkResult(cloudfs.LinkResult{
		Kind:           cloudfs.LinkKindImage,
		URL:            "https://img.example.com/pic.jpg",
		RequiresCookie: false,
	}, false)
	if img["requires_cookie"] != false || img["cookie_included"] != false {
		t.Fatalf("unexpected image flags: %+v", img)
	}
}

func TestFsLinkAndLabelValidationErrors(t *testing.T) {
	resetB2Flags(t)
	var stdout, stderr bytes.Buffer
	code := executeWith([]string{"fs", "link", "/a.mkv", "--kind", "bad", "--json"}, &stdout, &stderr)
	if code != ExitInvalidArgs || !strings.Contains(stdout.String(), "INVALID_ARGS") {
		t.Fatalf("fs link bad kind exit=%d stdout=%s", code, stdout.String())
	}

	resetB2Flags(t)
	stdout.Reset()
	stderr.Reset()
	code = executeWith([]string{"fs", "label", "create", "test", "--color", "neon", "--json"}, &stdout, &stderr)
	if code != ExitInvalidArgs || !strings.Contains(stdout.String(), "INVALID_ARGS") {
		t.Fatalf("fs label create bad color exit=%d stdout=%s", code, stdout.String())
	}

	resetB2Flags(t)
	stdout.Reset()
	stderr.Reset()
	code = executeWith([]string{"fs", "label", "tag", "/a.mkv", "--json"}, &stdout, &stderr)
	if code != ExitInvalidArgs || !strings.Contains(stdout.String(), "INVALID_ARGS") {
		t.Fatalf("fs label tag missing labels exit=%d stdout=%s", code, stdout.String())
	}

	resetB2Flags(t)
	stdout.Reset()
	stderr.Reset()
	code = executeWith([]string{"fs", "label", "tag", "/a.mkv", "watch", "--clear", "--json"}, &stdout, &stderr)
	if code != ExitInvalidArgs || !strings.Contains(stdout.String(), "INVALID_ARGS") {
		t.Fatalf("fs label tag --clear with args exit=%d stdout=%s", code, stdout.String())
	}
}

func TestFsUploadLocalValidationErrors(t *testing.T) {
	dir := t.TempDir()
	emptyFile := filepath.Join(dir, "empty.bin")
	if err := os.WriteFile(emptyFile, nil, 0644); err != nil {
		t.Fatalf("write empty file: %v", err)
	}

	cases := []struct {
		name     string
		args     []string
		wantCode string
	}{
		{"missing_to", []string{"fs", "upload", emptyFile, "--json"}, "INVALID_ARGS"},
		{"missing_file", []string{"fs", "upload", filepath.Join(dir, "nope.bin"), "--to", "/", "--json"}, "INVALID_ARGS"},
		{"directory", []string{"fs", "upload", dir, "--to", "/", "--json"}, "INVALID_ARGS"},
		{"empty_file", []string{"fs", "upload", emptyFile, "--to", "/", "--json"}, "UPLOAD_EMPTY"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			resetB2Flags(t)
			var stdout, stderr bytes.Buffer
			code := executeWith(tc.args, &stdout, &stderr)
			if code != ExitInvalidArgs {
				t.Fatalf("exit=%d want=2 stdout=%s stderr=%s", code, stdout.String(), stderr.String())
			}
			var env jsonEnvelope
			if err := json.Unmarshal(stdout.Bytes(), &env); err != nil {
				t.Fatalf("invalid JSON: %v raw=%q", err, stdout.String())
			}
			if env.OK || env.Error == nil || env.Error.Code != tc.wantCode {
				t.Fatalf("expected error code %s, got %+v", tc.wantCode, env)
			}
		})
	}
}

func TestFsCommandsRejectNegativeLimit(t *testing.T) {
	cases := []struct {
		name string
		args []string
	}{
		{"ls", []string{"fs", "ls", "--limit=-1", "--json"}},
		{"search", []string{"fs", "search", "/", "ep", "--limit=-1", "--json"}},
		{"star_list", []string{"fs", "star", "list", "--limit=-1", "--json"}},
		{"label_files", []string{"fs", "label", "files", "id1", "--limit=-1", "--json"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			resetB2Flags(t)
			var stdout, stderr bytes.Buffer
			code := executeWith(tc.args, &stdout, &stderr)
			if code != ExitInvalidArgs {
				t.Fatalf("exit=%d want=2 stdout=%s stderr=%s", code, stdout.String(), stderr.String())
			}
			var env jsonEnvelope
			if err := json.Unmarshal(stdout.Bytes(), &env); err != nil {
				t.Fatalf("invalid JSON: %v raw=%q", err, stdout.String())
			}
			if env.OK || env.Error == nil || env.Error.Code != "INVALID_ARGS" {
				t.Fatalf("expected INVALID_ARGS, got %+v", env)
			}
		})
	}
}
