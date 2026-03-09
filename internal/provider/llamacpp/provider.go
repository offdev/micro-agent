// Package llamacpp implements core.LLMProvider for a llama-server HTTP sidecar.
//
// The llama-server process runs co-located with the agent (default: localhost:8080)
// and exposes an OpenAI-compatible REST API. This package communicates over plain HTTP
// with no CGo, no embedding of llama.cpp, and no API key requirement.
//
// Provider also exposes Embed for generating float32 embedding vectors via the
// /v1/embeddings endpoint. Embed is not part of the core.LLMProvider interface;
// it is wired into memory.SQLiteStore as an EmbedFunc where needed.
package llamacpp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"offdev/micro-agent-go/internal/core"
)

const defaultBaseURL = "http://localhost:8080"

// Provider connects to a llama-server HTTP sidecar.
// It is safe for concurrent use; the underlying http.Client manages connection pooling.
type Provider struct {
	baseURL    string
	httpClient *http.Client
}

// New creates a Provider targeting baseURL.
// Pass an empty string to use the default (http://localhost:8080).
// The http.Client has no request timeout by default because LLM inference duration
// is unbounded and callers should control cancellation via context.
func New(baseURL string) *Provider {
	if baseURL == "" {
		baseURL = defaultBaseURL
	}
	return &Provider{
		baseURL:    strings.TrimRight(baseURL, "/"),
		httpClient: &http.Client{},
	}
}

// ---- wire types ---------------------------------------------------------------

type oaiMessage struct {
	Role       string        `json:"role"`
	Content    *string       `json:"content"`
	ToolCalls  []oaiToolCall `json:"tool_calls,omitempty"`
	ToolCallID string        `json:"tool_call_id,omitempty"`
	Name       string        `json:"name,omitempty"`
}

type oaiToolCall struct {
	ID       string      `json:"id"`
	Type     string      `json:"type"`
	Function oaiFunction `json:"function"`
}

type oaiFunction struct {
	Name      string `json:"name"`
	Arguments string `json:"arguments"` // JSON-encoded string
}

type oaiTool struct {
	Type     string `json:"type"`
	Function struct {
		Name        string          `json:"name"`
		Description string          `json:"description"`
		Parameters  json.RawMessage `json:"parameters"`
	} `json:"function"`
}

type chatRequest struct {
	Model       string       `json:"model"`
	Messages    []oaiMessage `json:"messages"`
	Tools       []oaiTool    `json:"tools,omitempty"`
	MaxTokens   int          `json:"max_tokens,omitempty"`
	Temperature float32      `json:"temperature,omitempty"`
	Stream      bool         `json:"stream"`
}

type chatResponse struct {
	Choices []struct {
		Message oaiMessage  `json:"message"`
		Delta   *oaiMessage `json:"delta,omitempty"`
	} `json:"choices"`
	Usage struct {
		PromptTokens     int `json:"prompt_tokens"`
		CompletionTokens int `json:"completion_tokens"`
	} `json:"usage"`
}

// ---- core.LLMProvider implementation ----------------------------------------

// Complete sends a synchronous chat completion request and returns the full response.
func (p *Provider) Complete(ctx context.Context, req *core.CompletionRequest) (*core.Response, error) {
	body, err := json.Marshal(p.buildChatRequest(req, false))
	if err != nil {
		return nil, fmt.Errorf("llamacpp: marshal: %w", err)
	}

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost,
		p.baseURL+"/v1/chat/completions", bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("llamacpp: build request: %w", err)
	}
	httpReq.Header.Set("Content-Type", "application/json")

	httpResp, err := p.httpClient.Do(httpReq)
	if err != nil {
		return nil, fmt.Errorf("llamacpp: http: %w", err)
	}
	defer httpResp.Body.Close()

	if httpResp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("llamacpp: http status %d", httpResp.StatusCode)
	}

	var chatResp chatResponse
	if err := json.NewDecoder(httpResp.Body).Decode(&chatResp); err != nil {
		return nil, fmt.Errorf("llamacpp: decode response: %w", err)
	}
	if len(chatResp.Choices) == 0 {
		return nil, fmt.Errorf("llamacpp: empty choices in response")
	}

	return oaiMessageToResponse(
		chatResp.Choices[0].Message,
		chatResp.Usage.PromptTokens,
		chatResp.Usage.CompletionTokens,
	), nil
}

// Stream starts a streaming chat completion and returns a channel of incremental deltas.
// The channel is closed after the final Done delta or on context cancellation.
// The caller must drain the channel to avoid goroutine leaks.
func (p *Provider) Stream(ctx context.Context, req *core.CompletionRequest) (<-chan core.Delta, error) {
	body, err := json.Marshal(p.buildChatRequest(req, true))
	if err != nil {
		return nil, fmt.Errorf("llamacpp: marshal: %w", err)
	}

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost,
		p.baseURL+"/v1/chat/completions", bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("llamacpp: build request: %w", err)
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Accept", "text/event-stream")

	httpResp, err := p.httpClient.Do(httpReq)
	if err != nil {
		return nil, fmt.Errorf("llamacpp: http: %w", err)
	}
	if httpResp.StatusCode != http.StatusOK {
		httpResp.Body.Close()
		return nil, fmt.Errorf("llamacpp: http status %d", httpResp.StatusCode)
	}

	// Buffer of 32 keeps the goroutine from blocking on slow consumers while
	// still bounding memory for long streaming responses.
	ch := make(chan core.Delta, 32)
	go func() {
		defer close(ch)
		defer httpResp.Body.Close()

		scanner := bufio.NewScanner(httpResp.Body)
		for scanner.Scan() {
			line := scanner.Text()
			if !strings.HasPrefix(line, "data: ") {
				continue
			}
			data := strings.TrimPrefix(line, "data: ")
			if data == "[DONE]" {
				select {
				case ch <- core.Delta{Done: true}:
				case <-ctx.Done():
				}
				return
			}

			var chunk chatResponse
			if err := json.Unmarshal([]byte(data), &chunk); err != nil {
				continue
			}
			if len(chunk.Choices) == 0 || chunk.Choices[0].Delta == nil {
				continue
			}
			delta := chunk.Choices[0].Delta
			var content string
			if delta.Content != nil {
				content = *delta.Content
			}
			if content == "" {
				continue
			}
			select {
			case ch <- core.Delta{Content: content}:
			case <-ctx.Done():
				return
			}
		}
	}()

	return ch, nil
}

// Models returns the list of models available from the llama-server instance.
func (p *Provider) Models(ctx context.Context) ([]core.ModelInfo, error) {
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodGet, p.baseURL+"/v1/models", nil)
	if err != nil {
		return nil, fmt.Errorf("llamacpp: build request: %w", err)
	}

	httpResp, err := p.httpClient.Do(httpReq)
	if err != nil {
		return nil, fmt.Errorf("llamacpp: http: %w", err)
	}
	defer httpResp.Body.Close()

	var modelsResp struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := json.NewDecoder(httpResp.Body).Decode(&modelsResp); err != nil {
		return nil, fmt.Errorf("llamacpp: decode models: %w", err)
	}

	infos := make([]core.ModelInfo, len(modelsResp.Data))
	for i, m := range modelsResp.Data {
		infos[i] = core.ModelInfo{ID: m.ID, Name: m.ID}
	}
	return infos, nil
}

// ---- Embed -------------------------------------------------------------------

// Embed generates a float32 embedding vector for text via /v1/embeddings.
// This method is not part of core.LLMProvider; it is wired into memory.SQLiteStore
// as a memory.EmbedFunc when long-term semantic search is desired.
func (p *Provider) Embed(ctx context.Context, text string) ([]float32, error) {
	reqBody, err := json.Marshal(map[string]any{"input": text})
	if err != nil {
		return nil, fmt.Errorf("llamacpp: embed marshal: %w", err)
	}

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost,
		p.baseURL+"/v1/embeddings", bytes.NewReader(reqBody))
	if err != nil {
		return nil, fmt.Errorf("llamacpp: embed build request: %w", err)
	}
	httpReq.Header.Set("Content-Type", "application/json")

	httpResp, err := p.httpClient.Do(httpReq)
	if err != nil {
		return nil, fmt.Errorf("llamacpp: embed http: %w", err)
	}
	defer httpResp.Body.Close()

	if httpResp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("llamacpp: embed http status %d", httpResp.StatusCode)
	}

	var embedResp struct {
		Data []struct {
			Embedding []float32 `json:"embedding"`
		} `json:"data"`
	}
	if err := json.NewDecoder(httpResp.Body).Decode(&embedResp); err != nil {
		return nil, fmt.Errorf("llamacpp: embed decode: %w", err)
	}
	if len(embedResp.Data) == 0 || len(embedResp.Data[0].Embedding) == 0 {
		return nil, fmt.Errorf("llamacpp: empty embedding response")
	}
	return embedResp.Data[0].Embedding, nil
}

// ---- helpers -----------------------------------------------------------------

func (p *Provider) buildChatRequest(req *core.CompletionRequest, stream bool) chatRequest {
	msgs := make([]oaiMessage, len(req.Messages))
	for i, m := range req.Messages {
		msgs[i] = coreMessageToOAI(m)
	}

	var tools []oaiTool
	if len(req.Tools) > 0 {
		tools = make([]oaiTool, len(req.Tools))
		for i, td := range req.Tools {
			var t oaiTool
			t.Type = "function"
			t.Function.Name = td.Name
			t.Function.Description = td.Description
			t.Function.Parameters = td.Parameters
			tools[i] = t
		}
	}

	return chatRequest{
		Model:       req.Model,
		Messages:    msgs,
		Tools:       tools,
		MaxTokens:   req.MaxTokens,
		Temperature: req.Temperature,
		Stream:      stream,
	}
}

func coreMessageToOAI(m core.Message) oaiMessage {
	msg := oaiMessage{
		Role:       string(m.Role),
		ToolCallID: m.ToolCallID,
		Name:       m.Name,
	}

	// Assistant messages with only tool calls have null content in the OpenAI API.
	if len(m.ToolCalls) == 0 || m.Content != "" {
		s := m.Content
		msg.Content = &s
	}

	if len(m.ToolCalls) > 0 {
		msg.ToolCalls = make([]oaiToolCall, len(m.ToolCalls))
		for i, tc := range m.ToolCalls {
			msg.ToolCalls[i] = oaiToolCall{
				ID:   tc.ID,
				Type: "function",
				Function: oaiFunction{
					Name:      tc.Name,
					Arguments: string(tc.Params),
				},
			}
		}
	}

	return msg
}

func oaiMessageToResponse(msg oaiMessage, inputTokens, outputTokens int) *core.Response {
	resp := &core.Response{
		InputTokens:  inputTokens,
		OutputTokens: outputTokens,
	}
	if msg.Content != nil {
		resp.Content = *msg.Content
	}
	for _, tc := range msg.ToolCalls {
		resp.ToolCalls = append(resp.ToolCalls, core.ToolCall{
			ID:     tc.ID,
			Name:   tc.Function.Name,
			Params: json.RawMessage(tc.Function.Arguments),
		})
	}
	return resp
}
