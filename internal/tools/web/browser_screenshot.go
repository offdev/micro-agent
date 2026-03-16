package web

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"offdev/micro-agent-go/internal/core"
)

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

