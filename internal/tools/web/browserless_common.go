package web

import (
	"net/http"
	"strings"
	"time"
)

const (
	browserlessTimeout    = 45 * time.Second
	browserlessMaxBytes   = 2 * 1024 * 1024 // 2 MB hard cap per response
	browserlessTextCutoff = webFetchMaxTextRune
)

// Generic Chrome desktop user agent used for all Browserless-driven page loads.
const browserlessChromeUserAgent = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/134.0.0.0 Safari/537.3"

const duckDuckGoSearchURL = "https://duckduckgo.com/html/?q=%s&ia=web"

// browserlessUserAgentPayload returns the userAgent value for Browserless REST payloads.
// The API expects an object (e.g. { "userAgent": "..." }), not a raw string.
func browserlessUserAgentPayload() map[string]any {
	return map[string]any{"userAgent": browserlessChromeUserAgent}
}

type browserlessClient struct {
	baseURL string
	client  *http.Client
}

func newBrowserlessClient(baseURL string) *browserlessClient {
	baseURL = strings.TrimSpace(baseURL)
	if baseURL == "" {
		return nil
	}
	baseURL = strings.TrimRight(baseURL, "/")
	return &browserlessClient{
		baseURL: baseURL,
		client:  &http.Client{Timeout: browserlessTimeout},
	}
}

