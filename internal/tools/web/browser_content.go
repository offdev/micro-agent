package web

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"

	"golang.org/x/net/html"

	"offdev/micro-agent-go/internal/core"
	"offdev/micro-agent-go/internal/tools/web/txtract"
)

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
			},
			"markdown": {
				"type": "boolean",
				"description": "When true (default), extract the main content and return it as Markdown. When false, return plain text content."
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
		URL      string `json:"url"`
		Markdown *bool  `json:"markdown,omitempty"`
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

	status := resp.StatusCode

	raw, err := io.ReadAll(io.LimitReader(resp.Body, browserlessMaxBytes))
	if err != nil {
		return "", fmt.Errorf("browser_content: read body: %w", err)
	}

	var text string
	if markdownEnabled(p.Markdown) {
		if root, err := html.Parse(bytes.NewReader(raw)); err == nil {
			if md, err := txtract.NodeToMarkdown(root); err == nil && md != "" {
				text = md
			}
		}
	}
	if text == "" {
		text = extractText(raw)
	}
	runes := []rune(text)
	if len(runes) > browserlessTextCutoff {
		text = string(runes[:browserlessTextCutoff]) + "\n[truncated]"
	}
	if status >= 400 && status <= 599 {
		slog.WarnContext(ctx, "browser_content http error",
			"status", status,
			"url", p.URL,
		)
		if status == http.StatusNotFound {
			return "", nil
		}
	}
	return fmt.Sprintf("HTTP %d\n\n%s", status, text), nil
}

