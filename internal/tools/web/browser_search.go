package web

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	"offdev/micro-agent-go/internal/core"
)

// searchResult is a minimal result entry returned by browser_search.
type searchResult struct {
	Title   string `json:"title"`
	URL     string `json:"url"`
	Snippet string `json:"snippet"`
}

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

