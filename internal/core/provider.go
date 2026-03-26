package core

import "context"

// LLMProvider is the interface for language model backends.
// Implementations must be safe for concurrent use across multiple agent sessions.
type LLMProvider interface {
	// Complete performs a synchronous, non-streaming completion and returns the full response.
	Complete(ctx context.Context, req *CompletionRequest) (*Response, error)

	// Stream starts a streaming completion and returns a channel of incremental deltas.
	// The caller must fully drain the channel; closing ctx cancels the stream.
	Stream(ctx context.Context, req *CompletionRequest) (<-chan Delta, error)

	// Models returns the list of models available from this provider.
	Models(ctx context.Context) ([]ModelInfo, error)
}

// CompletionRequest is the input to an LLM call.
type CompletionRequest struct {
	// Model is the provider-specific model identifier.
	Model string

	// Messages is the full conversation history passed to the model.
	Messages []Message

	// Tools is the set of tools the model may invoke. Empty means no tool use.
	Tools []ToolDef

	// MaxTokens caps the completion length. 0 uses the provider default.
	MaxTokens int

	// Temperature controls sampling randomness. 0 uses the provider default.
	Temperature float32

	// TopP is nucleus sampling threshold. 0 uses the provider default.
	TopP float32

	// TopK limits sampling to the top K tokens. 0 uses the provider default.
	TopK int

	// MinP is minimum token probability threshold. 0 uses the provider default.
	MinP float32

	// PresencePenalty penalises tokens present in the context. 0 uses the provider default.
	PresencePenalty float32

	// RepetitionPenalty penalises token repetition. 0 uses the provider default.
	RepetitionPenalty float32

	// ThinkingEnabled, when non-nil, requests reasoning/thinking output (e.g. enable_thinking for
	// llama-server/Qwen). Nil means omit the parameter and use provider default.
	ThinkingEnabled *bool
}

// Response is the result of a non-streaming LLM completion.
type Response struct {
	// Content is the text response. Empty when the model only issued tool calls.
	Content string

	// ToolCalls contains any tool invocations the model requested.
	ToolCalls []ToolCall

	// InputTokens is the number of prompt tokens consumed (0 if not reported).
	InputTokens int

	// OutputTokens is the number of completion tokens produced (0 if not reported).
	OutputTokens int
}

// Delta is a single chunk delivered by a streaming completion.
type Delta struct {
	// Content is the incremental text fragment for this chunk (thinking or main response).
	Content string

	// Done is true on the final chunk. No further chunks will follow.
	Done bool

	// Thinking is true when Content is reasoning/thinking from the model.
	// Thinking content is for display only and must not be stored in session history.
	// When false, Content is the main assistant reply.
	Thinking bool

	// Final is set on the chunk with Done true. It carries the accumulated
	// response (content + tool_calls) for this turn so the agent can append
	// the assistant message without a separate Complete call. Providers that
	// support streaming must set Final on the last delta; nil means the
	// provider did not supply a full response (e.g. thinking-only or legacy).
	Final *Response
}

// ModelInfo describes a single model available from a provider.
type ModelInfo struct {
	// ID is the provider-assigned model identifier (e.g. "llama-3.3-70b-q4").
	ID string

	// Name is a human-readable label, equal to ID when the provider does not supply one.
	Name string
}
