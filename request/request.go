package request

import (
	"bytes"
	"compress/flate"
	"compress/gzip"
	"io"
	"net/http"
	"net/http/cookiejar"
	urlPkg "net/url"
	"sync"
	"time"

	"github.com/zhifengle/rss2cloud/config"
)

var (
	ReqSiteConfig = ReadNodeSiteConfig()
	proxyURL      = getProxyURL()
	ua            = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/116.0.0.0 Safari/537.36"
	clientMap     = make(map[string]*http.Client)
	clientMapMu   sync.RWMutex
)

// ApplyConfig updates proxy and per-site HTTP headers from an explicitly loaded
// configuration and resets cached HTTP clients so subsequent requests use it.
func ApplyConfig(cfg *config.Config) {
	if cfg == nil {
		return
	}
	nextSites := make(NodeSiteConfig, len(cfg.Sites))
	for host, site := range cfg.Sites {
		headers := make(map[string]string, len(site.Headers))
		for k, v := range site.Headers {
			headers[k] = v
		}
		nextSites[host] = SiteConfig{
			HttpsAgent: site.HttpsAgent,
			Headers:    headers,
		}
	}
	clientMapMu.Lock()
	ReqSiteConfig = nextSites
	proxyURL = cfg.Proxy.HTTP
	clientMap = make(map[string]*http.Client)
	clientMapMu.Unlock()
}

// getProxyURL loads the proxy URL from configuration
func getProxyURL() string {
	cfg, _, err := config.LoadWithOptions(config.CLIParams{}, config.LoadOptions{})
	if err != nil {
		// Fallback to default on error
		return "http://127.0.0.1:10809"
	}
	return cfg.Proxy.HTTP
}

type SiteConfig struct {
	HttpsAgent string            `json:"httpsAgent,omitempty"`
	Headers    map[string]string `json:"headers,omitempty"`
}

type NodeSiteConfig = map[string]SiteConfig

func ReadNodeSiteConfig() NodeSiteConfig {
	// Use config.Load() to get unified configuration
	cfg, _, err := config.LoadWithOptions(config.CLIParams{}, config.LoadOptions{Sites: true})
	if err != nil {
		// Fallback to legacy behavior on error
		sites, err := config.LoadLegacySites()
		if err != nil {
			return make(NodeSiteConfig)
		}
		legacyConfig := make(NodeSiteConfig)
		for host, site := range sites {
			legacyConfig[host] = SiteConfig{
				HttpsAgent: site.HttpsAgent,
				Headers:    site.Headers,
			}
		}
		return legacyConfig
	}

	// Convert config.SiteConfig to request.SiteConfig
	result := make(NodeSiteConfig)
	for host, site := range cfg.Sites {
		result[host] = SiteConfig{
			HttpsAgent: site.HttpsAgent,
			Headers:    site.Headers,
		}
	}

	return result
}

func getClientByReq(req *http.Request) *http.Client {
	host := req.URL.Host
	clientMapMu.RLock()
	client := clientMap[host]
	clientMapMu.RUnlock()
	if client != nil {
		return client
	}

	clientMapMu.Lock()
	defer clientMapMu.Unlock()

	if clientMap[host] != nil {
		return clientMap[host]
	}

	var p func(*http.Request) (*urlPkg.URL, error)
	curConfig, ok := ReqSiteConfig[host]
	if ok && curConfig.HttpsAgent != "" {
		u, _ := http.ProxyFromEnvironment(req)
		if u == nil {
			proxy, _ := urlPkg.Parse(proxyURL)
			p = http.ProxyURL(proxy)
		} else {
			p = http.ProxyFromEnvironment
		}
	}
	transport := &http.Transport{
		Proxy:               p,
		DisableCompression:  true,
		TLSHandshakeTimeout: 10 * time.Second,
		// TLSClientConfig:     &tls.Config{InsecureSkipVerify: true},
	}
	jar, _ := cookiejar.New(nil)
	client = &http.Client{
		Transport: transport,
		Timeout:   20 * time.Second,
		Jar:       jar,
	}
	clientMap[host] = client
	return client
}

func Request(method, url string, body io.Reader, headers map[string]string) (*http.Response, error) {
	req, err := http.NewRequest(method, url, body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", ua)

	clientMapMu.RLock()
	curConfig, ok := ReqSiteConfig[req.URL.Host]
	clientMapMu.RUnlock()
	if ok {
		if curConfig.Headers != nil {
			for k, v := range curConfig.Headers {
				req.Header.Set(k, v)
			}
		}
	}
	client := getClientByReq(req)

	for k, v := range headers {
		req.Header.Set(k, v)
	}
	return client.Do(req)
}

func GetByte(url string, headers map[string]string) ([]byte, error) {
	if headers == nil {
		headers = make(map[string]string)
	}
	res, err := Request("GET", url, nil, headers)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()

	var reader io.ReadCloser
	switch res.Header.Get("Content-Encoding") {
	case "gzip":
		reader, err = gzip.NewReader(res.Body)
		if err != nil {
			return nil, err
		}
	case "deflate":
		reader = flate.NewReader(res.Body)
	default:
		reader = res.Body
	}
	defer reader.Close()

	body, err := io.ReadAll(reader)
	if err != nil && err != io.EOF {
		return nil, err
	}
	return body, nil
}

func Get(url string, headers map[string]string) (string, error) {
	if headers == nil {
		headers = make(map[string]string)
	}
	body, err := GetByte(url, headers)
	if err != nil {
		return "", err
	}
	return string(body), nil
}

func PostJson(url string, body []byte, headers map[string]string) ([]byte, error) {
	if headers == nil {
		headers = make(map[string]string)
	}
	headers["Content-Type"] = "application/json; charset=UTF-8"
	res, err := Request("POST", url, bytes.NewBuffer(body), headers)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()

	body, err = io.ReadAll(res.Body)
	if err != nil && err != io.EOF {
		return nil, err
	}
	return body, nil
}

func PostForm(url string, data urlPkg.Values, headers map[string]string) ([]byte, error) {
	if headers == nil {
		headers = make(map[string]string)
	}
	headers["Content-Type"] = "application/x-www-form-urlencoded"
	res, err := Request("POST", url, bytes.NewBufferString(data.Encode()), headers)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()

	body, err := io.ReadAll(res.Body)
	if err != nil && err != io.EOF {
		return nil, err
	}
	return body, nil
}
