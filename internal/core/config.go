package core

// From the Qwen docs:
/*
Thinking mode for general tasks:                      temperature=1.0, top_p=0.95, top_k=20, min_p=0.0, presence_penalty=1.5, repetition_penalty=1.0
Thinking mode for precise coding tasks (e.g. WebDev): temperature=0.6, top_p=0.95, top_k=20, min_p=0.0, presence_penalty=0.0, repetition_penalty=1.0
Instruct (or non-thinking) mode for general tasks:    temperature=0.7, top_p=0.8,  top_k=20, min_p=0.0, presence_penalty=1.5, repetition_penalty=1.0
Instruct (or non-thinking) mode for reasoning tasks:  temperature=1.0, top_p=0.95, top_k=20, min_p=0.0, presence_penalty=1.5, repetition_penalty=1.0
*/

// ModelConfig holds the model selection and generation parameters for a single agent.
type ModelConfig struct {
	// Provider is the LLM backend this agent calls. Must not be nil.
	Provider LLMProvider

	// Name is the provider-specific model identifier passed in every completion request.
	Name string

	// MaxTokens caps each completion. 0 defers to the provider default.
	MaxTokens int

	// Temperature controls sampling randomness. 0 defers to the provider default.
	Temperature float32

	// TopP is nucleus sampling threshold (e.g. 0.0–1.0). 0 defers to the provider default.
	TopP float32

	// TopK limits sampling to the top K tokens. 0 defers to the provider default.
	TopK int

	// MinP is minimum token probability threshold. 0 defers to the provider default.
	MinP float32

	// PresencePenalty penalises tokens that appear in the context. 0 defers to the provider default.
	PresencePenalty float32

	// RepetitionPenalty penalises token repetition (e.g. 1.0 = off). 0 defers to the provider default.
	RepetitionPenalty float32

	// ThinkingEnabled, when non-nil, requests reasoning/thinking output from the model when supported
	// (e.g. Qwen 3 via llama-server chat_template_kwargs enable_thinking). Nil means provider default.
	ThinkingEnabled *bool
}
