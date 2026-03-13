package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"offdev/micro-agent-go/internal/core"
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

// searchResult is a minimal result entry returned by browser_search.
type searchResult struct {
	Title   string `json:"title"`
	URL     string `json:"url"`
	Snippet string `json:"snippet"`
}

// ---- browser_search --------------------------------------------------------

type browserSearchTool struct {
	client *browserlessClient
}

// NewBrowserSearch returns a tool that performs a web search via Browserless
// (DuckDuckGo HTML). When baseURL is empty, Execute fails with BROWSERLESS_URL not configured.
func NewBrowserSearch(baseURL string) core.Tool {
	return &browserSearchTool{client: newBrowserlessClient(baseURL)}
}

func (browserSearchTool) Name() string { return "browser_search" }

func (browserSearchTool) Description() string {
	return "Search the web via DuckDuckGo's normal search page and return a list of top results."
}

func (browserSearchTool) Schema() json.RawMessage {
	return json.RawMessage(`{
		"type": "object",
		"properties": {
			"query": {
				"type": "string",
				"description": "Search query for DuckDuckGo."
			},
			"limit": {
				"type": "integer",
				"description": "Maximum number of results to return (default 5, max 10)."
			}
		},
		"required": ["query"]
	}`)
}

func (t *browserSearchTool) Execute(ctx context.Context, params json.RawMessage) (string, error) {
	if t.client == nil {
		return "", fmt.Errorf("browser_search: BROWSERLESS_URL is not configured")
	}
	var p struct {
		Query string `json:"query"`
		Limit int    `json:"limit"`
	}
	if err := json.Unmarshal(params, &p); err != nil {
		return "", fmt.Errorf("browser_search: parse params: %w", err)
	}
	if strings.TrimSpace(p.Query) == "" {
		return "", fmt.Errorf("browser_search: query is required")
	}
	if p.Limit <= 0 || p.Limit > 10 {
		p.Limit = 5
	}

	searchURL := fmt.Sprintf(duckDuckGoSearchURL, url.QueryEscape(p.Query))
	payload := map[string]any{
		"url":       searchURL,
		"userAgent": browserlessUserAgentPayload(),
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return "", fmt.Errorf("browser_search: encode request: %w", err)
	}

	u := t.client.baseURL + "/content"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u, strings.NewReader(string(body)))
	if err != nil {
		return "", fmt.Errorf("browser_search: build request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", browserlessChromeUserAgent)

	resp, err := t.client.client.Do(req)
	if err != nil {
		return "", fmt.Errorf("browser_search: request: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		snippet, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return "", fmt.Errorf("browser_search: HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(snippet)))
	}

	raw, err := io.ReadAll(io.LimitReader(resp.Body, browserlessMaxBytes))
	if err != nil {
		return "", fmt.Errorf("browser_search: read body: %w", err)
	}

	results := parseDuckDuckGoResults(raw, p.Limit)
	if len(results) == 0 {
		return "no results found", nil
	}

	var sb strings.Builder
	for i, r := range results {
		fmt.Fprintf(&sb, "[%d] %s\n%s\n%s\n\n", i+1, r.Title, r.URL, r.Snippet)
	}
	return strings.TrimRight(sb.String(), "\n"), nil
}

// parseDuckDuckGoResults performs a very small, best-effort extraction of
// search results from DuckDuckGo's HTML response. It intentionally avoids
// depending on the exact DOM structure; if parsing fails, it returns an empty
// slice and the caller can fall back to presenting the search URL.
func parseDuckDuckGoResults(raw []byte, limit int) []searchResult {
	html := string(raw)
	results := make([]searchResult, 0, limit)

	const itemMarker = `<a rel="nofollow" class="result__a" href="`
	for len(results) < limit {
		idx := strings.Index(html, itemMarker)
		if idx == -1 {
			break
		}
		html = html[idx+len(itemMarker):]
		endHref := strings.Index(html, `"`)
		if endHref == -1 {
			break
		}
		href := html[:endHref]

		titleStart := strings.Index(html, ">")
		if titleStart == -1 {
			break
		}
		html = html[titleStart+1:]
		titleEnd := strings.Index(html, "</a>")
		if titleEnd == -1 {
			break
		}
		title := stripHTML(html[:titleEnd])

		snippet := ""
		snippetMarker := `<a class="result__snippet"`
		if sIdx := strings.Index(html, snippetMarker); sIdx != -1 {
			frag := html[sIdx+len(snippetMarker):]
			gt := strings.Index(frag, ">")
			if gt != -1 {
				frag = frag[gt+1:]
				sEnd := strings.Index(frag, "</a>")
				if sEnd != -1 {
					snippet = stripHTML(frag[:sEnd])
				}
			}
		}

		results = append(results, searchResult{
			Title:   strings.TrimSpace(title),
			URL:     strings.TrimSpace(href),
			Snippet: strings.TrimSpace(snippet),
		})
	}

	return results
}

// stripHTML removes a minimal subset of HTML tags from s. It is not a general
// HTML sanitizer, just enough to make search titles/snippets readable.
func stripHTML(s string) string {
	var b strings.Builder
	inTag := false
	for _, r := range s {
		switch r {
		case '<':
			inTag = true
		case '>':
			inTag = false
		default:
			if !inTag {
				b.WriteRune(r)
			}
		}
	}
	return b.String()
}

// ---- browser_content ---------------------------------------------------------

type browserContentTool struct {
	client *browserlessClient
}

// NewBrowserContent returns a tool that fetches rendered page content via Browserless.
// When baseURL is empty, Execute fails fast with a clear error.
func NewBrowserContent(baseURL string) core.Tool {
	return &browserContentTool{client: newBrowserlessClient(baseURL)}
}

func (browserContentTool) Name() string { return "browser_content" }

func (browserContentTool) Description() string {
	return "Use a real browser (Browserless) to fetch rendered page content, including JavaScript-rendered text."
}

func (browserContentTool) Schema() json.RawMessage {
	return json.RawMessage(`{
		"type": "object",
		"properties": {
			"url": {
				"type": "string",
				"description": "URL to open in the browser."
			}
		},
		"required": ["url"]
	}`)
}

func (t *browserContentTool) Execute(ctx context.Context, params json.RawMessage) (string, error) {
	if t.client == nil {
		return "", fmt.Errorf("browser_content: BROWSERLESS_URL is not configured")
	}
	var p struct {
		URL string `json:"url"`
	}
	if err := json.Unmarshal(params, &p); err != nil {
		return "", fmt.Errorf("browser_content: parse params: %w", err)
	}
	if p.URL == "" {
		return "", fmt.Errorf("browser_content: url is required")
	}

	payload := map[string]any{
		"url":       p.URL,
		"userAgent": browserlessUserAgentPayload(),
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return "", fmt.Errorf("browser_content: encode request: %w", err)
	}

	u := t.client.baseURL + "/content"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u, strings.NewReader(string(body)))
	if err != nil {
		return "", fmt.Errorf("browser_content: build request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", browserlessChromeUserAgent)

	resp, err := t.client.client.Do(req)
	if err != nil {
		return "", fmt.Errorf("browser_content: request: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		snippet, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return "", fmt.Errorf("browser_content: HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(snippet)))
	}

	raw, err := io.ReadAll(io.LimitReader(resp.Body, browserlessMaxBytes))
	if err != nil {
		return "", fmt.Errorf("browser_content: read body: %w", err)
	}
	// Browserless /content returns rendered HTML; reuse extractText for consistency with web_fetch.
	text := extractText(raw)
	runes := []rune(text)
	if len(runes) > browserlessTextCutoff {
		text = string(runes[:browserlessTextCutoff]) + "\n[truncated]"
	}
	return text, nil
}

// ---- browser_screenshot ------------------------------------------------------

type browserScreenshotTool struct {
	client *browserlessClient
}

// NewBrowserScreenshot returns a tool that captures PNG screenshots via Browserless.
// When baseURL is empty, Execute fails fast with a clear error.
func NewBrowserScreenshot(baseURL string) core.Tool {
	return &browserScreenshotTool{client: newBrowserlessClient(baseURL)}
}

func (browserScreenshotTool) Name() string { return "browser_screenshot" }

func (browserScreenshotTool) Description() string {
	return "Capture a PNG screenshot of a page via Browserless, optionally full-page. Returns the path to the saved PNG file under the working directory."
}

func (browserScreenshotTool) Schema() json.RawMessage {
	return json.RawMessage(`{
		"type": "object",
		"properties": {
			"url": {
				"type": "string",
				"description": "URL to capture."
			},
			"full_page": {
				"type": "boolean",
				"description": "Capture the full scrollable page when true; otherwise the viewport only."
			}
		},
		"required": ["url"]
	}`)
}

func (t *browserScreenshotTool) Execute(ctx context.Context, params json.RawMessage) (string, error) {
	if t.client == nil {
		return "", fmt.Errorf("browser_screenshot: BROWSERLESS_URL is not configured")
	}
	var p struct {
		URL      string `json:"url"`
		FullPage bool   `json:"full_page"`
	}
	if err := json.Unmarshal(params, &p); err != nil {
		return "", fmt.Errorf("browser_screenshot: parse params: %w", err)
	}
	if p.URL == "" {
		return "", fmt.Errorf("browser_screenshot: url is required")
	}

	payload := map[string]any{
		"url":       p.URL,
		"userAgent": browserlessUserAgentPayload(),
		"gotoOptions": map[string]any{
			"waitUntil": "networkidle2",
		},
		"options": map[string]any{
			"type":     "png",
			"fullPage": p.FullPage,
		},
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return "", fmt.Errorf("browser_screenshot: encode request: %w", err)
	}

	u := t.client.baseURL + "/screenshot"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u, strings.NewReader(string(body)))
	if err != nil {
		return "", fmt.Errorf("browser_screenshot: build request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", browserlessChromeUserAgent)

	resp, err := t.client.client.Do(req)
	if err != nil {
		return "", fmt.Errorf("browser_screenshot: request: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		snippet, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return "", fmt.Errorf("browser_screenshot: HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(snippet)))
	}

	data, err := io.ReadAll(io.LimitReader(resp.Body, browserlessMaxBytes))
	if err != nil {
		return "", fmt.Errorf("browser_screenshot: read body: %w", err)
	}
	dir := "screenshots"
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", fmt.Errorf("browser_screenshot: create screenshots dir: %w", err)
	}

	filename := fmt.Sprintf("screenshot-%d.png", time.Now().UnixNano())
	path := filepath.Join(dir, filename)

	if err := os.WriteFile(path, data, 0o644); err != nil {
		return "", fmt.Errorf("browser_screenshot: write file: %w", err)
	}

	return path, nil
}
