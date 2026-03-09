// Package channel defines the Channel interface and its associated message types.
// A Channel is any input/output surface that can exchange messages with the agent runtime.
// CLI, Telegram, and cron/heartbeat are first-class channels.
// Adding a new channel requires only implementing this interface.
package channel

import "context"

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

	// Stream writes a streaming response chunk by chunk.
	// It blocks until the chunks channel is closed or ctx is cancelled.
	Stream(ctx context.Context, chunks <-chan string) error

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
}
