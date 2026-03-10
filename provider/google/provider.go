// Package google implements core.LLMProvider for the Google Gemini API
// (generativelanguage.googleapis.com).
//
// Authentication is via the API key passed to New; typically read from GOOGLE_API_KEY.
// This package has no external dependencies beyond the Go standard library and
// offdev/micro-agent-go/internal/core.
package google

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
	defaultBaseURL      = "https://generativelanguage.googleapis.com"
	defaultTimeout      = 120 * time.Second
	defaultMaxBodyBytes = 8 * 1024 * 1024
)

// Provider implements core.LLMProvider for Google Gemini. Safe for concurrent use.
type Provider struct {
	apiKey  string
	baseURL string
	client  *http.Client
}

// New creates a Google Gemini Provider with the given API key.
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

// Complete performs a synchronous generateContent call.
func (p *Provider) Complete(ctx context.Context, req *core.CompletionRequest) (*core.Response, error) {
	body, err := p.buildBody(req)
	if err != nil {
		return nil, err
	}
	path := fmt.Sprintf("/v1beta/models/%s:generateContent?key=%s", req.Model, p.apiKey)
	resp, err := p.post(ctx, path, body)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	data, err := io.ReadAll(io.LimitReader(resp.Body, defaultMaxBodyBytes))
	if err != nil {
		return nil, fmt.Errorf("google: read: %w", err)
	}

	var payload geminiResponse
	if err := json.Unmarshal(data, &payload); err != nil {
		return nil, fmt.Errorf("google: decode: %w", err)
	}
	return payload.toCoreResponse(), nil
}

// Stream starts a streaming generateContent call.
func (p *Provider) Stream(ctx context.Context, req *core.CompletionRequest) (<-chan core.Delta, error) {
	body, err := p.buildBody(req)
	if err != nil {
		return nil, err
	}
	path := fmt.Sprintf("/v1beta/models/%s:streamGenerateContent?alt=sse&key=%s", req.Model, p.apiKey)
	resp, err := p.post(ctx, path, body)
	if err != nil {
		return nil, err
	}
	ch := make(chan core.Delta, 16)
	go func() {
		defer close(ch)
		defer resp.Body.Close()
		p.readStream(ctx, resp.Body, ch)
	}()
	return ch, nil
}

// Models returns Gemini models available to the account.
func (p *Provider) Models(ctx context.Context) ([]core.ModelInfo, error) {
	path := fmt.Sprintf("/v1beta/models?key=%s", p.apiKey)
	resp, err := p.get(ctx, path)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	var payload struct {
		Models []struct {
			Name        string `json:"name"`
			DisplayName string `json:"displayName"`
		} `json:"models"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		return nil, fmt.Errorf("google: decode models: %w", err)
	}
	models := make([]core.ModelInfo, len(payload.Models))
	for i, m := range payload.Models {
		id := strings.TrimPrefix(m.Name, "models/")
		name := m.DisplayName
		if name == "" {
			name = id
		}
		models[i] = core.ModelInfo{ID: id, Name: name}
	}
	return models, nil
}

// ---- internal ----------------------------------------------------------------

func (p *Provider) post(ctx context.Context, path string, body []byte) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, p.baseURL+path, bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("google: build request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := p.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("google: %w", err)
	}
	if resp.StatusCode >= 400 {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		resp.Body.Close()
		return nil, fmt.Errorf("google: HTTP %d: %s", resp.StatusCode, b)
	}
	return resp, nil
}

func (p *Provider) get(ctx context.Context, path string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, p.baseURL+path, nil)
	if err != nil {
		return nil, fmt.Errorf("google: build request: %w", err)
	}
	resp, err := p.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("google: %w", err)
	}
	if resp.StatusCode >= 400 {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		resp.Body.Close()
		return nil, fmt.Errorf("google: HTTP %d: %s", resp.StatusCode, b)
	}
	return resp, nil
}

// Gemini wire types ------------------------------------------------------------

type geminiPart struct {
	Text string `json:"text,omitempty"`
	// Function call part
	FunctionCall *struct {
		Name string          `json:"name"`
		Args json.RawMessage `json:"args"`
	} `json:"functionCall,omitempty"`
	// Function response part
	FunctionResponse *struct {
		Name     string          `json:"name"`
		Response json.RawMessage `json:"response"`
	} `json:"functionResponse,omitempty"`
}

type geminiContent struct {
	Role  string       `json:"role"` // "user" | "model"
	Parts []geminiPart `json:"parts"`
}

type geminiTool struct {
	FunctionDeclarations []struct {
		Name        string          `json:"name"`
		Description string          `json:"description"`
		Parameters  json.RawMessage `json:"parameters"`
	} `json:"functionDeclarations"`
}

type geminiRequest struct {
	Contents         []geminiContent `json:"contents"`
	Tools            []geminiTool    `json:"tools,omitempty"`
	SystemInstruction *geminiContent `json:"systemInstruction,omitempty"`
	GenerationConfig  *struct {
		MaxOutputTokens int     `json:"maxOutputTokens,omitempty"`
		Temperature     float32 `json:"temperature,omitempty"`
	} `json:"generationConfig,omitempty"`
}

type geminiResponse struct {
	Candidates []struct {
		Content geminiContent `json:"content"`
	} `json:"candidates"`
	UsageMetadata struct {
		PromptTokenCount     int `json:"promptTokenCount"`
		CandidatesTokenCount int `json:"candidatesTokenCount"`
	} `json:"usageMetadata"`
}

func (r *geminiResponse) toCoreResponse() *core.Response {
	resp := &core.Response{
		InputTokens:  r.UsageMetadata.PromptTokenCount,
		OutputTokens: r.UsageMetadata.CandidatesTokenCount,
	}
	for _, cand := range r.Candidates {
		for _, part := range cand.Content.Parts {
			if part.Text != "" {
				resp.Content += part.Text
			}
			if part.FunctionCall != nil {
				resp.ToolCalls = append(resp.ToolCalls, core.ToolCall{
					ID:     part.FunctionCall.Name, // Gemini uses name as ID
					Name:   part.FunctionCall.Name,
					Params: part.FunctionCall.Args,
				})
			}
		}
	}
	return resp
}

func (p *Provider) buildBody(req *core.CompletionRequest) ([]byte, error) {
	gr := geminiRequest{}

	// Extract system prompt; Gemini handles it as systemInstruction.
	for _, m := range req.Messages {
		if m.Role == core.RoleSystem {
			gr.SystemInstruction = &geminiContent{
				Role:  "user",
				Parts: []geminiPart{{Text: m.Content}},
			}
			continue
		}

		role := "user"
		if m.Role == core.RoleAssistant {
			role = "model"
		}

		var parts []geminiPart
		if m.Content != "" {
			parts = append(parts, geminiPart{Text: m.Content})
		}
		for _, tc := range m.ToolCalls {
			parts = append(parts, geminiPart{
				FunctionCall: &struct {
					Name string          `json:"name"`
					Args json.RawMessage `json:"args"`
				}{Name: tc.Name, Args: tc.Params},
			})
		}
		if m.Role == core.RoleTool {
			// Tool results map to function response parts in a "user" turn.
			role = "user"
			resp, _ := json.Marshal(map[string]string{"result": m.Content})
			parts = append(parts, geminiPart{
				FunctionResponse: &struct {
					Name     string          `json:"name"`
					Response json.RawMessage `json:"response"`
				}{Name: m.Name, Response: resp},
			})
		}

		if len(parts) > 0 {
			gr.Contents = append(gr.Contents, geminiContent{Role: role, Parts: parts})
		}
	}

	if len(req.Tools) > 0 {
		gt := geminiTool{}
		for _, t := range req.Tools {
			gt.FunctionDeclarations = append(gt.FunctionDeclarations, struct {
				Name        string          `json:"name"`
				Description string          `json:"description"`
				Parameters  json.RawMessage `json:"parameters"`
			}{Name: t.Name, Description: t.Description, Parameters: t.Parameters})
		}
		gr.Tools = []geminiTool{gt}
	}

	if req.MaxTokens > 0 || req.Temperature > 0 {
		gr.GenerationConfig = &struct {
			MaxOutputTokens int     `json:"maxOutputTokens,omitempty"`
			Temperature     float32 `json:"temperature,omitempty"`
		}{MaxOutputTokens: req.MaxTokens, Temperature: req.Temperature}
	}

	return json.Marshal(gr)
}

// readStream parses Gemini SSE streaming responses.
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
		var resp geminiResponse
		if err := json.Unmarshal([]byte(payload), &resp); err != nil {
			continue
		}
		cr := resp.toCoreResponse()
		if cr.Content != "" {
			ch <- core.Delta{Content: cr.Content}
		}
		// Gemini signals end of stream by omitting candidates.
		if len(resp.Candidates) == 0 {
			ch <- core.Delta{Done: true}
			return
		}
	}
	ch <- core.Delta{Done: true}
}
