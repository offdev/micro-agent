package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"offdev/micro-agent-go/internal/core"
)

// SearchResult is a single entry returned by a SearchBackend.
type SearchResult struct {
	Title   string
	URL     string
	Snippet string
}

// SearchBackend is the pluggable interface for web search providers.
// Implementations must be safe for concurrent use.
type SearchBackend interface {
	Search(ctx context.Context, query string, limit int) ([]SearchResult, error)
}

// ---- Brave Search backend ----------------------------------------------------

// BraveBackend implements SearchBackend using the Brave Search API.
// Obtain an API key at https://brave.com/search/api/.
type BraveBackend struct {
	apiKey string
	client *http.Client
}

// NewBraveBackend creates a BraveBackend with the given API key.
func NewBraveBackend(apiKey string) *BraveBackend {
	return &BraveBackend{
		apiKey: apiKey,
		client: &http.Client{Timeout: 15 * time.Second},
	}
}

func (b *BraveBackend) Search(ctx context.Context, query string, limit int) ([]SearchResult, error) {
	if limit <= 0 {
		limit = 5
	}
	u := fmt.Sprintf("https://api.search.brave.com/res/v1/web/search?q=%s&count=%d",
		url.QueryEscape(query), limit)

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, fmt.Errorf("brave: build request: %w", err)
	}
	req.Header.Set("X-Subscription-Token", b.apiKey)
	req.Header.Set("Accept", "application/json")

	resp, err := b.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("brave: request: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return nil, fmt.Errorf("brave: HTTP %d: %s", resp.StatusCode, body)
	}

	var payload struct {
		Web struct {
			Results []struct {
				Title       string `json:"title"`
				URL         string `json:"url"`
				Description string `json:"description"`
			} `json:"results"`
		} `json:"web"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		return nil, fmt.Errorf("brave: decode response: %w", err)
	}

	results := make([]SearchResult, 0, len(payload.Web.Results))
	for _, r := range payload.Web.Results {
		results = append(results, SearchResult{
			Title:   r.Title,
			URL:     r.URL,
			Snippet: r.Description,
		})
	}
	return results, nil
}

// ---- SerpAPI backend ---------------------------------------------------------

// SerpAPIBackend implements SearchBackend using SerpAPI.
// Obtain an API key at https://serpapi.com/.
type SerpAPIBackend struct {
	apiKey string
	client *http.Client
}

// NewSerpAPIBackend creates a SerpAPIBackend with the given API key.
func NewSerpAPIBackend(apiKey string) *SerpAPIBackend {
	return &SerpAPIBackend{
		apiKey: apiKey,
		client: &http.Client{Timeout: 15 * time.Second},
	}
}

func (s *SerpAPIBackend) Search(ctx context.Context, query string, limit int) ([]SearchResult, error) {
	if limit <= 0 {
		limit = 5
	}
	u := fmt.Sprintf("https://serpapi.com/search?q=%s&num=%d&api_key=%s",
		url.QueryEscape(query), limit, s.apiKey)

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, fmt.Errorf("serpapi: build request: %w", err)
	}

	resp, err := s.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("serpapi: request: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return nil, fmt.Errorf("serpapi: HTTP %d: %s", resp.StatusCode, body)
	}

	var payload struct {
		OrganicResults []struct {
			Title   string `json:"title"`
			Link    string `json:"link"`
			Snippet string `json:"snippet"`
		} `json:"organic_results"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		return nil, fmt.Errorf("serpapi: decode response: %w", err)
	}

	results := make([]SearchResult, 0, len(payload.OrganicResults))
	for _, r := range payload.OrganicResults {
		results = append(results, SearchResult{
			Title:   r.Title,
			URL:     r.Link,
			Snippet: r.Snippet,
		})
	}
	return results, nil
}

// ---- web_search tool ---------------------------------------------------------

type webSearchTool struct {
	backend SearchBackend
}

// NewWebSearch returns a tool that searches the web using backend.
// backend must be non-nil; construct one with NewBraveBackend or NewSerpAPIBackend.
func NewWebSearch(backend SearchBackend) core.Tool {
	return &webSearchTool{backend: backend}
}

func (webSearchTool) Name() string        { return "web_search" }
func (webSearchTool) Description() string { return "Search the web and return a list of results." }
func (webSearchTool) Schema() json.RawMessage {
	return json.RawMessage(`{
		"type": "object",
		"properties": {
			"query": {"type": "string", "description": "Search query."},
			"limit": {"type": "integer", "description": "Maximum number of results (default 5, max 10)."}
		},
		"required": ["query"]
	}`)
}

func (t *webSearchTool) Execute(ctx context.Context, params json.RawMessage) (string, error) {
	var p struct {
		Query string `json:"query"`
		Limit int    `json:"limit"`
	}
	if err := json.Unmarshal(params, &p); err != nil {
		return "", fmt.Errorf("web_search: parse params: %w", err)
	}
	if p.Query == "" {
		return "", fmt.Errorf("web_search: query is required")
	}
	if p.Limit <= 0 || p.Limit > 10 {
		p.Limit = 5
	}

	results, err := t.backend.Search(ctx, p.Query, p.Limit)
	if err != nil {
		return "", fmt.Errorf("web_search: %w", err)
	}
	if len(results) == 0 {
		return "no results found", nil
	}

	var sb strings.Builder
	for i, r := range results {
		fmt.Fprintf(&sb, "[%d] %s\n%s\n%s\n\n", i+1, r.Title, r.URL, r.Snippet)
	}
	return strings.TrimRight(sb.String(), "\n"), nil
}
