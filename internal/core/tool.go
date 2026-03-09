package core

import (
	"context"
	"encoding/json"
)

// Tool is the interface every agent tool must implement.
// Implementations must be safe for concurrent use; the agent loop dispatches
// tool calls concurrently across goroutines.
type Tool interface {
	// Name is the identifier the model uses to invoke this tool. Must be unique per agent.
	Name() string

	// Description is the human-readable summary injected into the model's tool list.
	Description() string

	// Schema returns the JSON Schema object describing the tool's parameter structure.
	// The schema is sent to the model verbatim; it must be a valid JSON Schema object.
	Schema() json.RawMessage

	// Execute runs the tool with the given JSON-encoded parameters and returns a text result.
	// Returning an error causes the agent loop to surface the error as the tool result text.
	Execute(ctx context.Context, params json.RawMessage) (string, error)
}

// ToolDef is the JSON-serialisable representation of a Tool sent to the LLM.
type ToolDef struct {
	Name        string
	Description string

	// Parameters is a JSON Schema object; passed through to the provider without modification.
	Parameters json.RawMessage
}
