package core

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
}
