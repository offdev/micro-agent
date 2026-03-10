// Package openai implements core.LLMProvider for the OpenAI Chat Completions API.
//
// Authentication is via the key passed to New; typically read from OPENAI_API_KEY.
// This package has no external dependencies beyond the Go standard library and
// offdev/micro-agent-go/internal/core.
package openai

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
	defaultBaseURL      = "https://api.openai.com"
	defaultTimeout      = 120 * time.Second
	defaultMaxBodyBytes = 8 * 1024 * 1024
)

// Provider implements core.LLMProvider for OpenAI. Safe for concurrent use.
type Provider struct {
	apiKey  string
	baseURL string
	client  *http.Client
}

// New creates a Provider with the given API key.
func New(apiKey string) *Provider {
	return &Provider{
		apiKey:  apiKey,
		baseURL: defaultBaseURL,
		client:  &http.Client{Timeout: defaultTimeout},
	}
}

// WithBaseURL overrides the API base URL.
func (p *Provider) WithBaseURL(u string) *Provider {
	p.baseURL = strings.TrimRight(u, "/")
	return p
}

// Complete performs a synchronous chat completion.
func (p *Provider) Complete(ctx context.Context, req *core.CompletionRequest) (*core.Response, error) {
	body, err := p.buildBody(req, false)
	if err != nil {
		return nil, err
	}
	resp, err := p.post(ctx, "/v1/chat/completions", body)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	data, err := io.ReadAll(io.LimitReader(resp.Body, defaultMaxBodyBytes))
	if err != nil {
		return nil, fmt.Errorf("openai: read: %w", err)
	}

	var payload oaiResponse
	if err := json.Unmarshal(data, &payload); err != nil {
		return nil, fmt.Errorf("openai: decode: %w", err)
	}
	return payload.toCoreResponse(), nil
}

// Stream starts a streaming chat completion.
func (p *Provider) Stream(ctx context.Context, req *core.CompletionRequest) (<-chan core.Delta, error) {
	body, err := p.buildBody(req, true)
	if err != nil {
		return nil, err
	}
	resp, err := p.post(ctx, "/v1/chat/completions", body)
	if err != nil {
		return nil, err
	}
	ch := make(chan core.Delta, 16)
	go func() {
		defer close(ch)
		defer resp.Body.Close()
		readSSE(ctx, resp.Body, ch)
	}()
	return ch, nil
}

// Models returns available OpenAI models.
func (p *Provider) Models(ctx context.Context) ([]core.ModelInfo, error) {
	resp, err := p.get(ctx, "/v1/models")
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	var payload struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		return nil, fmt.Errorf("openai: decode models: %w", err)
	}
	models := make([]core.ModelInfo, len(payload.Data))
	for i, m := range payload.Data {
		models[i] = core.ModelInfo{ID: m.ID, Name: m.ID}
	}
	return models, nil
}

// ---- internal ----------------------------------------------------------------

func (p *Provider) post(ctx context.Context, path string, body []byte) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, p.baseURL+path, bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("openai: build request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+p.apiKey)
	req.Header.Set("Content-Type", "application/json")
	return p.checkResponse(p.client.Do(req))
}

func (p *Provider) get(ctx context.Context, path string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, p.baseURL+path, nil)
	if err != nil {
		return nil, fmt.Errorf("openai: build request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+p.apiKey)
	return p.checkResponse(p.client.Do(req))
}

func (p *Provider) checkResponse(resp *http.Response, err error) (*http.Response, error) {
	if err != nil {
		return nil, fmt.Errorf("openai: %w", err)
	}
	if resp.StatusCode >= 400 {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		resp.Body.Close()
		return nil, fmt.Errorf("openai: HTTP %d: %s", resp.StatusCode, b)
	}
	return resp, nil
}

// oaiMessage is the OpenAI chat message wire type.
type oaiMessage struct {
	Role      string        `json:"role"`
	Content   string        `json:"content,omitempty"`
	ToolCalls []oaiToolCall `json:"tool_calls,omitempty"`
	// For tool result messages.
	ToolCallID string `json:"tool_call_id,omitempty"`
	Name       string `json:"name,omitempty"`
}

type oaiToolCall struct {
	ID       string `json:"id"`
	Type     string `json:"type"`
	Function struct {
		Name      string          `json:"name"`
		Arguments json.RawMessage `json:"arguments"`
	} `json:"function"`
}

type oaiTool struct {
	Type     string `json:"type"`
	Function struct {
		Name        string          `json:"name"`
		Description string          `json:"description"`
		Parameters  json.RawMessage `json:"parameters"`
	} `json:"function"`
}

type oaiRequest struct {
	Model       string       `json:"model"`
	Messages    []oaiMessage `json:"messages"`
	Tools       []oaiTool    `json:"tools,omitempty"`
	MaxTokens   int          `json:"max_tokens,omitempty"`
	Temperature float32      `json:"temperature,omitempty"`
	Stream      bool         `json:"stream,omitempty"`
}

type oaiResponse struct {
	Choices []struct {
		Message oaiMessage `json:"message"`
	} `json:"choices"`
	Usage struct {
		PromptTokens     int `json:"prompt_tokens"`
		CompletionTokens int `json:"completion_tokens"`
	} `json:"usage"`
}

func (r *oaiResponse) toCoreResponse() *core.Response {
	resp := &core.Response{
		InputTokens:  r.Usage.PromptTokens,
		OutputTokens: r.Usage.CompletionTokens,
	}
	if len(r.Choices) > 0 {
		m := r.Choices[0].Message
		resp.Content = m.Content
		for _, tc := range m.ToolCalls {
			resp.ToolCalls = append(resp.ToolCalls, core.ToolCall{
				ID:     tc.ID,
				Name:   tc.Function.Name,
				Params: tc.Function.Arguments,
			})
		}
	}
	return resp
}

func (p *Provider) buildBody(req *core.CompletionRequest, stream bool) ([]byte, error) {
	msgs := make([]oaiMessage, 0, len(req.Messages))
	for _, m := range req.Messages {
		om := oaiMessage{Role: string(m.Role), Content: m.Content}
		if m.Role == core.RoleTool {
			om.ToolCallID = m.ToolCallID
			om.Name = m.Name
		}
		for _, tc := range m.ToolCalls {
			om.ToolCalls = append(om.ToolCalls, oaiToolCall{
				ID:   tc.ID,
				Type: "function",
				Function: struct {
					Name      string          `json:"name"`
					Arguments json.RawMessage `json:"arguments"`
				}{Name: tc.Name, Arguments: tc.Params},
			})
		}
		msgs = append(msgs, om)
	}

	var tools []oaiTool
	for _, t := range req.Tools {
		ot := oaiTool{Type: "function"}
		ot.Function.Name = t.Name
		ot.Function.Description = t.Description
		ot.Function.Parameters = t.Parameters
		tools = append(tools, ot)
	}

	return json.Marshal(oaiRequest{
		Model:       req.Model,
		Messages:    msgs,
		Tools:       tools,
		MaxTokens:   req.MaxTokens,
		Temperature: req.Temperature,
		Stream:      stream,
	})
}

// readSSE consumes an OpenAI SSE stream and sends deltas to ch.
func readSSE(ctx context.Context, body io.Reader, ch chan<- core.Delta) {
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
		var chunk struct {
			Choices []struct {
				Delta struct {
					Content string `json:"content"`
				} `json:"delta"`
				FinishReason string `json:"finish_reason"`
			} `json:"choices"`
		}
		if err := json.Unmarshal([]byte(payload), &chunk); err != nil {
			continue
		}
		if len(chunk.Choices) > 0 {
			d := chunk.Choices[0].Delta.Content
			if d != "" {
				ch <- core.Delta{Content: d}
			}
			if chunk.Choices[0].FinishReason == "stop" {
				ch <- core.Delta{Done: true}
				return
			}
		}
	}
}
