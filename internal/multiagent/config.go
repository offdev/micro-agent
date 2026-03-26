package multiagent

// subAgentConfig describes the JSON configuration for a single sub-agent
// loaded from ~/.micro-agent/agents/<id>.json.
//
// All fields are optional; unset fields inherit values from the base model
// provided at load time.
type subAgentConfig struct {
	// ID is optional; when set it must match the basename of the config file.
	ID string `json:"id,omitempty"`

	// Model selects a provider-specific model name; when empty, the supervisor's
	// default model name is used.
	Model string `json:"model,omitempty"`

	// Generation parameters override the supervisor defaults when non-nil.
	Temperature       *float32 `json:"temperature,omitempty"`
	TopP              *float32 `json:"top_p,omitempty"`
	TopK              *int     `json:"top_k,omitempty"`
	MinP              *float32 `json:"min_p,omitempty"`
	PresencePenalty   *float32 `json:"presence_penalty,omitempty"`
	RepetitionPenalty *float32 `json:"repetition_penalty,omitempty"`

	// ThinkingEnabled requests reasoning/thinking output when the provider supports it (e.g. Qwen 3.5
	// via llama-server: sends chat_template_kwargs enable_thinking). Omitted or nil uses provider default.
	ThinkingEnabled *bool `json:"thinking_enabled,omitempty"`

	// Tools is the list of built-in tools this sub-agent should have access to.
	// Each entry must match one of the recognised tool identifiers; unknown
	// names are ignored with a warning.
	Tools []string `json:"tools,omitempty"`
}
