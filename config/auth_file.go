package config

import (
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
)

var (
	cookieOrder    = []string{"UID", "CID", "SEID", "KID"}
	requiredCookie = []string{"UID", "CID", "SEID"}
)

// CookieMeta holds non-sensitive summary information about a 115 cookie string.
type CookieMeta struct {
	Present      bool     `json:"present"`
	Keys         []string `json:"keys"`
	Missing      []string `json:"missing,omitempty"`
	ClientTag    string   `json:"client_tag,omitempty"`
	UserIDMasked string   `json:"user_id_masked,omitempty"`
	Length       int      `json:"length"`
}

// MaskValue masks a sensitive string keeping at most 2 prefix and 2 suffix chars.
func MaskValue(value string) string {
	if value == "" {
		return ""
	}
	if len(value) <= 4 {
		return "***"
	}
	return value[:2] + "***" + value[len(value)-2:]
}

// ParseCookieString parses a standard HTTP Cookie header string into key/value pairs.
func ParseCookieString(raw string) map[string]string {
	out := make(map[string]string)
	for _, pair := range strings.Split(raw, ";") {
		pair = strings.TrimSpace(pair)
		if pair == "" {
			continue
		}
		parts := strings.SplitN(pair, "=", 2)
		if len(parts) == 2 {
			k := strings.TrimSpace(parts[0])
			v := strings.TrimSpace(parts[1])
			if k != "" {
				out[k] = v
			}
		}
	}
	return out
}

// InspectCookieMetadata extracts masked metadata and checks required cookie keys.
func InspectCookieMetadata(raw string) CookieMeta {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return CookieMeta{
			Present: false,
			Keys:    []string{},
			Missing: append([]string(nil), requiredCookie...),
		}
	}
	parsed := ParseCookieString(trimmed)
	keys := make([]string, 0, len(parsed))
	for _, k := range cookieOrder {
		if parsed[k] != "" {
			keys = append(keys, k)
		}
	}
	var missing []string
	for _, k := range requiredCookie {
		if parsed[k] == "" {
			missing = append(missing, k)
		}
	}
	uid := parsed["UID"]
	clientTag := ""
	userIDMasked := ""
	if uid != "" {
		parts := strings.Split(uid, "_")
		if len(parts) >= 1 {
			userIDMasked = MaskValue(parts[0])
		}
		if len(parts) >= 2 {
			clientTag = parts[1]
		}
	}
	return CookieMeta{
		Present:      true,
		Keys:         keys,
		Missing:      missing,
		ClientTag:    clientTag,
		UserIDMasked: userIDMasked,
		Length:       len(trimmed),
	}
}

// SanitizeHeaders masks sensitive HTTP header values (case-insensitive).
func SanitizeHeaders(headers map[string]string) map[string]string {
	if len(headers) == 0 {
		return nil
	}
	out := make(map[string]string, len(headers))
	for k, v := range headers {
		lk := strings.ToLower(k)
		if lk == "cookie" || lk == "authorization" || strings.Contains(lk, "token") || strings.Contains(lk, "secret") || strings.Contains(lk, "api-key") || strings.Contains(lk, "apikey") {
			out[k] = MaskValue(v)
		} else {
			out[k] = v
		}
	}
	return out
}

func maskParsedURLUser(u *url.URL) string {
	copyURL := *u
	copyURL.User = nil
	rendered := copyURL.String()
	prefix := copyURL.Scheme + "://"
	if copyURL.Scheme != "" && strings.HasPrefix(rendered, prefix) {
		return prefix + "***@" + strings.TrimPrefix(rendered, prefix)
	}
	return "***@" + rendered
}

// SanitizeProxyURL masks embedded userinfo credentials in a proxy URL.
func SanitizeProxyURL(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	u, err := url.Parse(trimmed)
	if err == nil {
		if u.User == nil {
			return trimmed
		}
		return maskParsedURLUser(u)
	}
	atIdx := strings.LastIndex(trimmed, "@")
	if atIdx < 0 {
		return trimmed
	}
	if sepIdx := strings.Index(trimmed, "://"); sepIdx >= 0 && sepIdx+3 <= atIdx {
		return trimmed[:sepIdx+3] + "***" + trimmed[atIdx:]
	}
	return "***" + trimmed[atIdx:]
}

func isSensitiveQueryKey(key string) bool {
	lk := strings.ToLower(key)
	for _, needle := range []string{"token", "key", "secret", "pass", "auth", "sig", "cookie", "credential"} {
		if strings.Contains(lk, needle) {
			return true
		}
	}
	return false
}

// SanitizeURL masks embedded userinfo credentials and sensitive query parameters in a URL.
func SanitizeURL(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return SanitizeProxyURL(trimmed)
	}
	hasUser := u.User != nil
	q := u.Query()
	redactedQuery := false
	for k, vals := range q {
		if !isSensitiveQueryKey(k) {
			continue
		}
		for i := range vals {
			vals[i] = "REDACTED"
		}
		q[k] = vals
		redactedQuery = true
	}
	if !hasUser && !redactedQuery {
		return trimmed
	}
	copyURL := *u
	if redactedQuery {
		copyURL.RawQuery = q.Encode()
	}
	if hasUser {
		return maskParsedURLUser(&copyURL)
	}
	return copyURL.String()
}

// ResolveCookieTarget determines where imported/login cookies should be written
// without failing if the target cookie file does not yet exist.
func ResolveCookieTarget(configPath string) (targetPath string, hasInlineCookies bool, tomlPath string, err error) {
	if configPath != "" {
		tomlPath = configPath
	} else if path, found := FindConfigFile(); found {
		tomlPath = path
	}

	if tomlPath != "" {
		cfg, loadErr := LoadTOML(tomlPath)
		if loadErr != nil {
			return "", false, tomlPath, loadErr
		}
		hasInlineCookies = strings.TrimSpace(cfg.Auth.Cookies) != ""
		if cfg.Auth.CookiesFile != "" {
			return ResolveCookiesFile(cfg.Auth.CookiesFile, tomlPath), hasInlineCookies, tomlPath, nil
		}
		return filepath.Join(filepath.Dir(tomlPath), ".cookies"), hasInlineCookies, tomlPath, nil
	}

	return ExistingCookiePathOrDefault(), false, "", nil
}

// WriteCookiesFileAtomic writes cookies to path atomically with 0600 permissions.
func WriteCookiesFileAtomic(path, cookies string) error {
	if strings.TrimSpace(path) == "" {
		return fmt.Errorf("cookie target path is empty")
	}
	dir := filepath.Dir(path)
	if dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return err
		}
	}
	tmp, err := os.CreateTemp(dir, ".cookies-*.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	cleanup := func() {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
	}
	if err := tmp.Chmod(0o600); err != nil {
		// Best effort on platforms that ignore POSIX file mode bits.
		_ = err
	}
	if _, err := tmp.WriteString(strings.TrimSpace(cookies)); err != nil {
		cleanup()
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	if err := os.Rename(tmpPath, path); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	return nil
}
