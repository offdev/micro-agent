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
	"time"

	"golang.org/x/net/html"

	"offdev/micro-agent-go/internal/core"
	"offdev/micro-agent-go/internal/tools/web/txtract"
)

const (
	webFetchMaxBytes    = 512 * 1024 // 512 KB — trim before text extraction
	webFetchMaxTextRune = 10_000     // character limit on extracted text returned to the model
	webFetchTimeout     = 10 * time.Second
)

type webFetchTool struct {
	client *http.Client
}

// NewWebFetch returns a tool that downloads a URL and returns its plain-text content.
func NewWebFetch() core.Tool {
	return &webFetchTool{
		client: &http.Client{Timeout: webFetchTimeout},
	}
}

func (webFetchTool) Name() string { return "web_fetch" }

func (webFetchTool) Description() string {
	return "Fallback web capabilities, no javascript support. Download a URL and return its plain-text content."
}

func (webFetchTool) Schema() json.RawMessage {
	return json.RawMessage(`{
		"type": "object",
		"properties": {
			"url": {
				"type": "string",
				"description": "URL to fetch."
			},
			"markdown": {
				"type": "boolean",
				"description": "When true (default), extract the main content and return it as Markdown. When false, return plain text content."
			}
		},
		"required": ["url"]
	}`)
}

func (t *webFetchTool) Execute(ctx context.Context, params json.RawMessage) (string, error) {
	var p struct {
		URL      string `json:"url"`
		Markdown *bool  `json:"markdown,omitempty"`
	}
	if err := json.Unmarshal(params, &p); err != nil {
		return "", fmt.Errorf("web_fetch: parse params: %w", err)
	}
	if p.URL == "" {
		return "", fmt.Errorf("web_fetch: url is required")
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, p.URL, nil)
	if err != nil {
		return "", fmt.Errorf("web_fetch: build request: %w", err)
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (compatible; micro-agent/1.0)")

	resp, err := t.client.Do(req)
	if err != nil {
		return "", fmt.Errorf("web_fetch: request: %w", err)
	}
	defer resp.Body.Close()

	status := resp.StatusCode

	body, err := io.ReadAll(io.LimitReader(resp.Body, webFetchMaxBytes))
	if err != nil {
		return "", fmt.Errorf("web_fetch: read body: %w", err)
	}

	ct := resp.Header.Get("Content-Type")
	var text string
	if strings.Contains(ct, "text/html") || strings.Contains(ct, "application/xhtml") {
		if markdownEnabled(p.Markdown) {
			if root, err := html.Parse(bytes.NewReader(body)); err == nil {
				if md, err := txtract.NodeToMarkdown(root); err == nil && md != "" {
					text = md
				}
			}
		}
		if text == "" {
			text = extractText(body)
		}
	} else {
		text = string(body)
	}

	runes := []rune(text)
	if len(runes) > webFetchMaxTextRune {
		text = string(runes[:webFetchMaxTextRune]) + "\n[truncated]"
	}

	if status >= 400 && status <= 599 {
		slog.WarnContext(ctx, "web_fetch http error",
			"status", status,
			"url", p.URL,
		)
		if status == http.StatusNotFound {
			return "", nil
		}
	}

	return fmt.Sprintf("HTTP %d\n\n%s", status, text), nil
}

func markdownEnabled(flag *bool) bool {
	if flag == nil {
		return true
	}
	return *flag
}

// extractText strips HTML tags and normalises whitespace.
// It skips content inside <script>, <style>, <head>, and <noscript> elements.
// This is a best-effort implementation; attribute values containing '>' may
// cause minor artefacts in malformed HTML.
func extractText(data []byte) string {
	var sb strings.Builder
	skipDepth := 0

	i := 0
	n := len(data)
	for i < n {
		if data[i] != '<' {
			if skipDepth == 0 {
				sb.WriteByte(data[i])
			}
			i++
			continue
		}

		j := i + 1
		for j < n && data[j] != '>' {
			j++
		}
		if j >= n {
			i++
			continue
		}

		raw := string(data[i+1 : j])
		i = j + 1

		tagLower := strings.ToLower(strings.TrimSpace(raw))
		closing := strings.HasPrefix(tagLower, "/")
		if closing {
			tagLower = tagLower[1:]
		}
		tagName := tagLower
		if idx := strings.IndexAny(tagName, " \t\n\r/"); idx >= 0 {
			tagName = tagName[:idx]
		}

		switch tagName {
		case "script", "style", "head", "noscript":
			if closing {
				if skipDepth > 0 {
					skipDepth--
				}
			} else {
				skipDepth++
			}
		case "br", "p", "div", "h1", "h2", "h3", "h4", "h5", "h6", "li", "tr", "td", "th":
			if skipDepth == 0 && !closing {
				sb.WriteByte('\n')
			}
		}
	}

	lines := strings.Split(sb.String(), "\n")
	out := make([]string, 0, len(lines))
	for _, line := range lines {
		if trimmed := strings.TrimSpace(line); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return strings.Join(out, "\n")
}

