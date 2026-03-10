// Package anthropic implements core.LLMProvider for the Anthropic Messages API.
//
// Authentication is via the ANTHROPIC_API_KEY environment variable or by
// passing the key to New directly.
//
// This package has no external dependencies beyond the Go standard library and
// offdev/micro-agent-go/internal/core.
package anthropic

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"offdev/micro-agent-go/internal/core"
)

const (
	defaultBaseURL        = "https://api.anthropic.com"
	anthropicVersion      = "2023-06-01"
	defaultTimeout        = 120 * time.Second
	defaultMaxBodyBytes   = 8 * 1024 * 1024 // 8 MB
)

// Provider implements core.LLMProvider against the Anthropic Messages API.
// Safe for concurrent use.
type Provider struct {
	apiKey  string
	baseURL string
	client  *http.Client
}

// New creates an Anthropic Provider. Pass the API key directly; use os.Getenv("ANTHROPIC_API_KEY")
// to read it from the environment.
func New(apiKey string) *Provider {
	return &Provider{
		apiKey:  apiKey,
		baseURL: defaultBaseURL,
		client:  &http.Client{Timeout: defaultTimeout},
	}
}

// WithBaseURL overrides the API base URL (useful for proxies or testing).
func (p *Provider) WithBaseURL(u string) *Provider {
	p.baseURL = strings.TrimRight(u, "/")
	return p
}

// Complete sends a synchronous completion request and returns the full response.
func (p *Provider) Complete(ctx context.Context, req *core.CompletionRequest) (*core.Response, error) {
	body, err := p.buildRequestBody(req, false)
	if err != nil {
		return nil, err
	}

	httpResp, err := p.do(ctx, "POST", "/v1/messages", body)
	if err != nil {
		return nil, err
	}
	defer httpResp.Body.Close()

	data, err := io.ReadAll(io.LimitReader(httpResp.Body, defaultMaxBodyBytes))
	if err != nil {
		return nil, fmt.Errorf("anthropic: read response: %w", err)
	}

	var msg anthropicMessage
	if err := json.Unmarshal(data, &msg); err != nil {
		return nil, fmt.Errorf("anthropic: decode response: %w", err)
	}

	return msg.toCoreResponse(), nil
}

// Stream starts a streaming completion and delivers incremental deltas on the returned channel.
// The caller must drain the channel. Closing ctx cancels the stream.
func (p *Provider) Stream(ctx context.Context, req *core.CompletionRequest) (<-chan core.Delta, error) {
	body, err := p.buildRequestBody(req, true)
	if err != nil {
		return nil, err
	}

	httpResp, err := p.do(ctx, "POST", "/v1/messages", body)
	if err != nil {
		return nil, err
	}

	ch := make(chan core.Delta, 16)
	go func() {
		defer close(ch)
		defer httpResp.Body.Close()
		p.readStream(ctx, httpResp.Body, ch)
	}()
	return ch, nil
}

// Models returns available Anthropic models.
func (p *Provider) Models(ctx context.Context) ([]core.ModelInfo, error) {
	resp, err := p.do(ctx, "GET", "/v1/models", nil)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	var payload struct {
		Data []struct {
			ID          string `json:"id"`
			DisplayName string `json:"display_name"`
		} `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		return nil, fmt.Errorf("anthropic: decode models: %w", err)
	}
	models := make([]core.ModelInfo, len(payload.Data))
	for i, m := range payload.Data {
		name := m.DisplayName
		if name == "" {
			name = m.ID
		}
		models[i] = core.ModelInfo{ID: m.ID, Name: name}
	}
	return models, nil
}

// ---- internal ----------------------------------------------------------------

func (p *Provider) do(ctx context.Context, method, path string, body []byte) (*http.Response, error) {
	var bodyReader io.Reader
	if body != nil {
		bodyReader = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, p.baseURL+path, bodyReader)
	if err != nil {
		return nil, fmt.Errorf("anthropic: build request: %w", err)
	}
	req.Header.Set("x-api-key", p.apiKey)
	req.Header.Set("anthropic-version", anthropicVersion)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")

	resp, err := p.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("anthropic: %w", err)
	}
	if resp.StatusCode >= 400 {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		resp.Body.Close()
		return nil, fmt.Errorf("anthropic: HTTP %d: %s", resp.StatusCode, b)
	}
	return resp, nil
}

// anthropic request/response wire types ----------------------------------------

type anthropicContent struct {
	Type string `json:"type"` // "text" | "tool_use" | "tool_result"
	Text string `json:"text,omitempty"`
	// Tool use fields
	ID    string          `json:"id,omitempty"`
	Name  string          `json:"name,omitempty"`
	Input json.RawMessage `json:"input,omitempty"`
}

type anthropicMessage struct {
	Content []anthropicContent `json:"content"`
	Usage   struct {
		InputTokens  int `json:"input_tokens"`
		OutputTokens int `json:"output_tokens"`
	} `json:"usage"`
}

func (m *anthropicMessage) toCoreResponse() *core.Response {
	resp := &core.Response{
		InputTokens:  m.Usage.InputTokens,
		OutputTokens: m.Usage.OutputTokens,
	}
	for _, c := range m.Content {
		switch c.Type {
		case "text":
			resp.Content += c.Text
		case "tool_use":
			resp.ToolCalls = append(resp.ToolCalls, core.ToolCall{
				ID:     c.ID,
				Name:   c.Name,
				Params: c.Input,
			})
		}
	}
	return resp
}

type anthropicTool struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	InputSchema json.RawMessage `json:"input_schema"`
}

type anthropicRequest struct {
	Model     string              `json:"model"`
	MaxTokens int                 `json:"max_tokens"`
	Messages  []anthropicWireMsg  `json:"messages"`
	Tools     []anthropicTool     `json:"tools,omitempty"`
	Stream    bool                `json:"stream,omitempty"`
}

type anthropicWireMsg struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

func (p *Provider) buildRequestBody(req *core.CompletionRequest, stream bool) ([]byte, error) {
	maxTokens := req.MaxTokens
	if maxTokens == 0 {
		maxTokens = 4096
	}

	// Anthropic does not accept a "system" role in the messages array; it is a
	// top-level field. We extract it here and add it separately.
	var systemPrompt string
	msgs := make([]anthropicWireMsg, 0, len(req.Messages))
	for _, m := range req.Messages {
		switch m.Role {
		case core.RoleSystem:
			systemPrompt = m.Content
		case core.RoleUser, core.RoleAssistant:
			msgs = append(msgs, anthropicWireMsg{Role: string(m.Role), Content: m.Content})
		}
	}

	ar := anthropicRequest{
		Model:     req.Model,
		MaxTokens: maxTokens,
		Messages:  msgs,
		Stream:    stream,
	}

	// Build the full request as a map to inject the optional system field.
	type fullRequest struct {
		anthropicRequest
		System string          `json:"system,omitempty"`
		Tools  []anthropicTool `json:"tools,omitempty"`
	}
	full := fullRequest{
		anthropicRequest: ar,
		System:           systemPrompt,
	}
	for _, t := range req.Tools {
		full.Tools = append(full.Tools, anthropicTool{
			Name:        t.Name,
			Description: t.Description,
			InputSchema: t.Parameters,
		})
	}

	return json.Marshal(full)
}

// readStream consumes an Anthropic SSE stream and sends text deltas to ch.
func (p *Provider) readStream(ctx context.Context, body io.Reader, ch chan<- core.Delta) {
	scanner := bufio.NewScanner(body)
	for scanner.Scan() {
		if ctx.Err() != nil {
			return
		}
		line := scanner.Text()
		if !strings.HasPrefix(line, "data: ") {
			continue
		}
		payload := line[6:]
		if payload == "[DONE]" {
			ch <- core.Delta{Done: true}
			return
		}
		var event struct {
			Type  string `json:"type"`
			Delta struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"delta"`
		}
		if err := json.Unmarshal([]byte(payload), &event); err != nil {
			continue
		}
		if event.Type == "content_block_delta" && event.Delta.Type == "text_delta" {
			ch <- core.Delta{Content: event.Delta.Text}
		}
		if event.Type == "message_stop" {
			ch <- core.Delta{Done: true}
			return
		}
	}
}
