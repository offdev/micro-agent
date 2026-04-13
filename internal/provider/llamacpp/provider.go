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
	"encoding/base64"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"sort"
	"strings"

	"offdev/micro-agent-go/internal/core"
)

const defaultBaseURL = "http://localhost:8080"

// Provider connects to a llama-server HTTP sidecar.
// It is safe for concurrent use; the underlying http.Client manages connection pooling.
type Provider struct {
	baseURL    string
	httpClient *http.Client
	traceLog   *slog.Logger // optional; when set, log raw message when parsed content/tool_calls empty but usage reports output tokens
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

// SetTraceLogger sets a logger for diagnostic trace when the server returns output
// tokens but parsed content and tool_calls are empty (e.g. to inspect response shape).
// Optional; pass nil to disable.
func (p *Provider) SetTraceLogger(log *slog.Logger) {
	p.traceLog = log
}

// ---- wire types ---------------------------------------------------------------

// oaiContent unmarshals from either a JSON string or an array of content parts
// (e.g. [{"type":"text","text":"..."}]). Some backends return content as array
// after tool-use turns; parsing both shapes avoids empty response when the model
// produced text we would otherwise drop.
type oaiContent struct {
	text string
}

func (c *oaiContent) UnmarshalJSON(data []byte) error {
	var s string
	if err := json.Unmarshal(data, &s); err == nil {
		c.text = s
		return nil
	}
	var parts []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if err := json.Unmarshal(data, &parts); err != nil {
		return err
	}
	for _, p := range parts {
		if p.Type == "text" {
			c.text += p.Text
		}
	}
	return nil
}

func (c *oaiContent) MarshalJSON() ([]byte, error) {
	if c == nil {
		return []byte("null"), nil
	}
	return json.Marshal(c.text)
}

func (c *oaiContent) String() string {
	if c == nil {
		return ""
	}
	return c.text
}

// oaiReqMessage is the outbound chat message shape. Content is JSON-encoded as either
// a string or a multimodal part array (OpenAI-style text + image_url).
type oaiReqMessage struct {
	Role       string          `json:"role"`
	Content    json.RawMessage `json:"content,omitempty"`
	ToolCalls  []oaiToolCall   `json:"tool_calls,omitempty"`
	ToolCallID string          `json:"tool_call_id,omitempty"`
	Name       string          `json:"name,omitempty"`
}

type oaiMessage struct {
	Role             string        `json:"role"`
	Content          *oaiContent   `json:"content"`
	ReasoningContent *oaiContent   `json:"reasoning_content,omitempty"`
	ToolCalls        []oaiToolCall `json:"tool_calls,omitempty"`
	ToolCallID       string        `json:"tool_call_id,omitempty"`
	Name             string        `json:"name,omitempty"`
}

type oaiToolCall struct {
	Index    int         `json:"index"`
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
	Model              string          `json:"model"`
	Messages           []oaiReqMessage `json:"messages"`
	Tools              []oaiTool       `json:"tools,omitempty"`
	MaxTokens          int             `json:"max_tokens,omitempty"`
	Temperature        float32         `json:"temperature,omitempty"`
	TopP               *float32        `json:"top_p,omitempty"`
	TopK               *int            `json:"top_k,omitempty"`
	MinP               *float32        `json:"min_p,omitempty"`
	PresencePenalty    *float32        `json:"presence_penalty,omitempty"`
	RepetitionPenalty  *float32        `json:"repetition_penalty,omitempty"`
	Stream             bool            `json:"stream"`
	ChatTemplateKwargs map[string]any  `json:"chat_template_kwargs,omitempty"`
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
	cr, err := p.buildChatRequest(req, false)
	if err != nil {
		return nil, err
	}
	body, err := json.Marshal(cr)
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

	msg := chatResp.Choices[0].Message
	resp := oaiMessageToResponse(msg, chatResp.Usage.PromptTokens, chatResp.Usage.CompletionTokens)
	if p.traceLog != nil && chatResp.Usage.CompletionTokens > 0 && resp.Content == "" && len(resp.ToolCalls) == 0 {
		raw, _ := json.Marshal(msg)
		p.traceLog.Log(ctx, core.LevelTrace, "llamacpp response shape", "raw_message", string(raw))
	}
	return resp, nil
}

// Stream starts a streaming chat completion and returns a channel of incremental deltas.
// The channel is closed after the final Done delta or on context cancellation.
// The caller must drain the channel to avoid goroutine leaks.
func (p *Provider) Stream(ctx context.Context, req *core.CompletionRequest) (<-chan core.Delta, error) {
	cr, err := p.buildChatRequest(req, true)
	if err != nil {
		return nil, err
	}
	body, err := json.Marshal(cr)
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

		var accumulatedContent strings.Builder
		var accumulatedToolCalls []core.ToolCall
		toolCallByIndex := make(map[int]*core.ToolCall)

		flushToolCalls := func() {
			if len(toolCallByIndex) == 0 {
				return
			}
			indices := make([]int, 0, len(toolCallByIndex))
			for i := range toolCallByIndex {
				indices = append(indices, i)
			}
			sort.Ints(indices)
			for _, i := range indices {
				accumulatedToolCalls = append(accumulatedToolCalls, *toolCallByIndex[i])
			}
			toolCallByIndex = make(map[int]*core.ToolCall)
		}

		scanner := bufio.NewScanner(httpResp.Body)
		for scanner.Scan() {
			line := scanner.Text()
			if !strings.HasPrefix(line, "data: ") {
				continue
			}
			data := strings.TrimPrefix(line, "data: ")
			if data == "[DONE]" {
				flushToolCalls()
				final := &core.Response{
					Content:   accumulatedContent.String(),
					ToolCalls: accumulatedToolCalls,
				}
				select {
				case ch <- core.Delta{Done: true, Final: final}:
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

			if delta.ReasoningContent != nil {
				reasoning := delta.ReasoningContent.String()
				if reasoning != "" {
					select {
					case ch <- core.Delta{Content: reasoning, Thinking: true}:
					case <-ctx.Done():
						return
					}
				}
			}
			if delta.Content != nil {
				content := delta.Content.String()
				if content != "" {
					accumulatedContent.WriteString(content)
					select {
					case ch <- core.Delta{Content: content, Thinking: false}:
					case <-ctx.Done():
						return
					}
				}
			}
			for _, tc := range delta.ToolCalls {
				idx := tc.Index
				if tc.ID != "" || tc.Function.Name != "" || tc.Function.Arguments != "" {
					if toolCallByIndex[idx] == nil {
						toolCallByIndex[idx] = &core.ToolCall{}
					}
					if tc.ID != "" {
						toolCallByIndex[idx].ID = tc.ID
					}
					if tc.Function.Name != "" {
						toolCallByIndex[idx].Name = tc.Function.Name
					}
					if tc.Function.Arguments != "" {
						// Streamed arguments are incremental; append to existing.
						existing := toolCallByIndex[idx].Params
						toolCallByIndex[idx].Params = append(existing, []byte(tc.Function.Arguments)...)
					}
				}
			}
		}
		// Stream ended without [DONE]; send final delta with what we have.
		flushToolCalls()
		final := &core.Response{
			Content:   accumulatedContent.String(),
			ToolCalls: accumulatedToolCalls,
		}
		select {
		case ch <- core.Delta{Done: true, Final: final}:
		case <-ctx.Done():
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

func (p *Provider) buildChatRequest(req *core.CompletionRequest, stream bool) (chatRequest, error) {
	msgs := make([]oaiReqMessage, len(req.Messages))
	for i, m := range req.Messages {
		om, err := coreMessageToOAIRequest(m)
		if err != nil {
			return chatRequest{}, err
		}
		msgs[i] = om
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

	cr := chatRequest{
		Model:       req.Model,
		Messages:    msgs,
		Tools:       tools,
		MaxTokens:   req.MaxTokens,
		Temperature: req.Temperature,
		Stream:      stream,
	}
	if req.TopP != 0 {
		cr.TopP = &req.TopP
	}
	if req.TopK != 0 {
		cr.TopK = &req.TopK
	}
	if req.MinP != 0 {
		cr.MinP = &req.MinP
	}
	if req.PresencePenalty != 0 {
		cr.PresencePenalty = &req.PresencePenalty
	}
	if req.RepetitionPenalty != 0 {
		cr.RepetitionPenalty = &req.RepetitionPenalty
	}
	if req.ThinkingEnabled != nil {
		cr.ChatTemplateKwargs = map[string]any{"enable_thinking": *req.ThinkingEnabled}
	}
	return cr, nil
}

func buildVisionContentParts(text string, images []core.MessageImage) []map[string]any {
	var parts []map[string]any
	if t := strings.TrimSpace(text); t != "" {
		parts = append(parts, map[string]any{"type": "text", "text": t})
	}
	for _, img := range images {
		mime := strings.TrimSpace(img.MIME)
		if mime == "" {
			mime = "image/png"
		}
		b64 := base64.StdEncoding.EncodeToString(img.Data)
		parts = append(parts, map[string]any{
			"type": "image_url",
			"image_url": map[string]string{
				"url": "data:" + mime + ";base64," + b64,
			},
		})
	}
	return parts
}

func coreMessageToOAIRequest(m core.Message) (oaiReqMessage, error) {
	msg := oaiReqMessage{
		Role:       string(m.Role),
		ToolCallID: m.ToolCallID,
		Name:       m.Name,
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

	hasVision := m.Role == core.RoleUser && len(m.Images) > 0
	if hasVision {
		parts := buildVisionContentParts(m.Content, m.Images)
		raw, err := json.Marshal(parts)
		if err != nil {
			return oaiReqMessage{}, fmt.Errorf("llamacpp: marshal vision content: %w", err)
		}
		msg.Content = raw
		return msg, nil
	}

	// Assistant messages with only tool calls omit content in the OpenAI API.
	if len(m.ToolCalls) == 0 || m.Content != "" {
		raw, err := json.Marshal(m.Content)
		if err != nil {
			return oaiReqMessage{}, fmt.Errorf("llamacpp: marshal message content: %w", err)
		}
		msg.Content = raw
	}
	return msg, nil
}

func oaiMessageToResponse(msg oaiMessage, inputTokens, outputTokens int) *core.Response {
	resp := &core.Response{
		InputTokens:  inputTokens,
		OutputTokens: outputTokens,
	}
	if msg.Content != nil {
		resp.Content = msg.Content.String()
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
