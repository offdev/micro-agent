// Package core defines the fundamental types and interfaces for the micro-agent runtime.
// All other packages in the module depend on core; core has no internal project dependencies.
package core

import "encoding/json"

// Role identifies the author of a message in a conversation.
type Role string

const (
	RoleSystem    Role = "system"
	RoleUser      Role = "user"
	RoleAssistant Role = "assistant"
	RoleTool      Role = "tool"
)

// Message is a single turn in a conversation.
type Message struct {
	Role Role

	// Content is the text body. Empty for assistant messages that contain only tool calls.
	Content string

	// Images is optional vision input (typically RoleUser). Serialized to the provider as
	// image_url parts alongside Content as text; kept only in the in-memory session.
	Images []MessageImage

	// ToolCalls is set when Role == RoleAssistant and the model requested tool executions.
	ToolCalls []ToolCall

	// ToolCallID is the call ID this result satisfies. Set when Role == RoleTool.
	ToolCallID string

	// Name is the tool name for tool-result messages. Set when Role == RoleTool.
	Name string
}

// MessageImage holds raw raster image bytes for vision-capable chat completions
// (OpenAI-style multimodal content with image_url parts).
type MessageImage struct {
	MIME string
	Data []byte
}

// ToolCall is a single tool invocation requested by the model.
type ToolCall struct {
	// ID is the opaque identifier assigned by the model. Must be echoed back in the tool result.
	ID string

	// Name is the registered tool name.
	Name string

	// Params is the raw JSON object matching the tool's declared parameter schema.
	Params json.RawMessage
}

// ToolResult is the outcome of executing a ToolCall.
type ToolResult struct {
	// CallID must match the originating ToolCall.ID.
	CallID string

	// Name is the tool name, carried for logging and callback use.
	Name string

	// Content is the text output returned to the model on success.
	Content string

	// Err is non-nil when execution failed. The agent loop converts it to a content string.
	Err error
}

// Conversation is a sequence of messages forming an agent session.
type Conversation struct {
	// ID uniquely identifies this conversation (typically the channel session ID).
	ID string

	Messages []Message
}

// NewConversation allocates an empty Conversation with the given ID.
func NewConversation(id string) *Conversation {
	return &Conversation{ID: id}
}

// Append adds a message to the end of the conversation.
func (c *Conversation) Append(msg Message) {
	c.Messages = append(c.Messages, msg)
}

// LastMessageContent returns the Content of the most recent message with the given role, or "" if none.
// Index-based backward loop; no allocation.
func LastMessageContent(msgs []Message, role Role) string {
	for i := len(msgs) - 1; i >= 0; i-- {
		if msgs[i].Role == role {
			return msgs[i].Content
		}
	}
	return ""
}

// Clone returns a shallow copy of the conversation with an independent message slice.
func (c *Conversation) Clone() *Conversation {
	msgs := make([]Message, len(c.Messages))
	copy(msgs, c.Messages)
	return &Conversation{ID: c.ID, Messages: msgs}
}
