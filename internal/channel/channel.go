// Package channel defines the Channel interface and its associated message types.
// A Channel is any input/output surface that can exchange messages with the agent runtime.
// CLI, Telegram, and cron/heartbeat are first-class channels.
// Adding a new channel requires only implementing this interface.
package channel

import "context"

// StreamChunk is a single chunk of streamed output, optionally marked as thinking.
// Thinking chunks are for display only and must not be persisted in session history.
type StreamChunk struct {
	Content  string
	Thinking bool
}

// Channel is the interface that all input/output surfaces must implement.
// Implementations must be safe for concurrent use.
type Channel interface {
	// ID returns a unique identifier for this channel instance.
	ID() string

	// Receive blocks until the next inbound message arrives.
	// Returns context.Canceled (or another ctx error) when the context is done.
	Receive(ctx context.Context) (*InboundMessage, error)

	// Send delivers a complete outbound message to the channel's recipient.
	Send(ctx context.Context, msg *OutboundMessage) error

	// StreamChunks writes streaming output with optional thinking vs content distinction.
	// When Thinking is true, Content is reasoning (display only); otherwise it is the reply.
	// It blocks until the chunks channel is closed or ctx is cancelled.
	StreamChunks(ctx context.Context, chunks <-chan StreamChunk) error

	// Close releases all resources held by the channel.
	Close() error
}

// InboundMessage is a message received from a channel.
type InboundMessage struct {
	// SessionID identifies the conversation session this message belongs to.
	// For single-user channels (CLI), this is a fixed constant.
	SessionID string

	// Content is the text body of the message.
	Content string
}

// OutboundMessage is a message to be delivered to a channel recipient.
type OutboundMessage struct {
	// SessionID identifies the destination session.
	SessionID string

	// Content is the text body of the message.
	Content string

	// ParseMode is optional channel-specific formatting (e.g. "HTML", "Markdown" for Telegram).
	// Empty means plain text.
	ParseMode string
}
