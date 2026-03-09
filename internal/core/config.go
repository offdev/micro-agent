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

// AgentConfig is the full configuration for constructing an Agent.
// Prefer constructing Agent directly for most use cases; AgentConfig is a
// convenience type for config-file-driven wiring.
type AgentConfig struct {
	// ID is a unique identifier for the agent instance.
	ID string

	// Instructions is the system prompt injected at the start of every conversation.
	Instructions string

	// Model holds the provider and generation parameters.
	Model ModelConfig
}
