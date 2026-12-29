package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestInspectCookieMetadataAndMask(t *testing.T) {
	meta := InspectCookieMetadata("UID=123456_A1; CID=abcdef; SEID=99887766; KID=xyz")
	if !meta.Present || len(meta.Missing) != 0 {
		t.Fatalf("unexpected meta: %+v", meta)
	}
	if meta.ClientTag != "A1" || meta.UserIDMasked != "12***56" {
		t.Fatalf("unexpected uid fields: %+v", meta)
	}
	if len(meta.Keys) != 4 {
		t.Fatalf("expected 4 keys, got %v", meta.Keys)
	}

	missing := InspectCookieMetadata("UID=123456_A1")
	if len(missing.Missing) != 2 {
		t.Fatalf("expected 2 missing keys, got %v", missing.Missing)
	}
}

func TestSanitizeHeadersMasksSensitiveKeys(t *testing.T) {
	got := SanitizeHeaders(map[string]string{
		"Cookie":        "UID=secretvalue",
		"Authorization": "Bearer abcdef1234",
		"User-Agent":    "rss2cloud/1.0",
	})
	if strings.Contains(got["Cookie"], "secretvalue") || strings.Contains(got["Authorization"], "abcdef1234") {
		t.Fatalf("sensitive headers leaked: %+v", got)
	}
	if got["User-Agent"] != "rss2cloud/1.0" {
		t.Fatalf("non-sensitive header altered: %+v", got)
	}
}

func TestSanitizeProxyURLAndSanitizeURL(t *testing.T) {
	if got := SanitizeProxyURL("http://alice:s3cr3t@proxy.local:8080"); got != "http://***@proxy.local:8080" {
		t.Fatalf("SanitizeProxyURL = %q, want http://***@proxy.local:8080", got)
	}
	if got := SanitizeProxyURL("http://proxy.local:8080"); got != "http://proxy.local:8080" {
		t.Fatalf("SanitizeProxyURL no-auth altered: %q", got)
	}
	if got := SanitizeProxyURL("   "); got != "" {
		t.Fatalf("SanitizeProxyURL empty = %q", got)
	}

	rawRSS := "https://user:pass@mikanani.me/RSS/Bangumi?bangumiId=1&token=supersecret&passkey=pk123"
	gotRSS := SanitizeURL(rawRSS)
	if strings.Contains(gotRSS, "supersecret") || strings.Contains(gotRSS, "pk123") || strings.Contains(gotRSS, "user:pass") {
		t.Fatalf("SanitizeURL leaked secrets: %q", gotRSS)
	}
	if !strings.Contains(gotRSS, "bangumiId=1") || !strings.Contains(gotRSS, "token=REDACTED") || !strings.Contains(gotRSS, "passkey=REDACTED") {
		t.Fatalf("SanitizeURL unexpected output: %q", gotRSS)
	}
	plain := "https://mikanani.me/RSS/Bangumi?bangumiId=1"
	if got := SanitizeURL(plain); got != plain {
		t.Fatalf("SanitizeURL altered non-sensitive URL: got %q want %q", got, plain)
	}
}

func TestResolveCookieTargetAndAtomicWrite(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.toml")
	if err := os.WriteFile(cfgPath, []byte("[auth]\ncookies_file = \"auth/115.cookies\"\n"), 0644); err != nil {
		t.Fatalf("write config.toml: %v", err)
	}
	target, inline, tomlPath, err := ResolveCookieTarget(cfgPath)
	if err != nil {
		t.Fatalf("ResolveCookieTarget: %v", err)
	}
	if inline || tomlPath != cfgPath {
		t.Fatalf("unexpected result: inline=%v toml=%q", inline, tomlPath)
	}
	want := filepath.Join(dir, "auth", "115.cookies")
	if target != want {
		t.Fatalf("target=%q want=%q", target, want)
	}

	if err := WriteCookiesFileAtomic(target, "UID=1_A1; CID=2; SEID=3"); err != nil {
		t.Fatalf("WriteCookiesFileAtomic: %v", err)
	}
	data, err := os.ReadFile(target)
	if err != nil || string(data) != "UID=1_A1; CID=2; SEID=3" {
		t.Fatalf("unexpected file contents: %q err=%v", string(data), err)
	}
}
