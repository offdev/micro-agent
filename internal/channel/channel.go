// Package channel defines the Channel interface and its associated message types.
// A Channel is any input/output surface that can exchange messages with the agent runtime.
// CLI, HTTP, Telegram, and cron/heartbeat are first-class channels.
// Adding a new channel requires only implementing this interface.
package channel

import (
	"context"
	"fmt"
	"strings"
)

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

// Attachment is text extracted from a user document (e.g. .txt, .pdf) for model context.
type Attachment struct {
	// Filename is the original basename when known.
	Filename string
	// MIME is the reported content type when known (may be empty).
	MIME string
	// Text is UTF-8 plain text extracted for the model.
	Text string
}

// InboundMessage is a message received from a channel.
type InboundMessage struct {
	// SessionID identifies the conversation session this message belongs to.
	// For single-user channels (CLI), this is a fixed constant.
	SessionID string

	// Content is the text body of the message.
	Content string

	// Attachments are optional extracted document texts (see Attachment).
	Attachments []Attachment
}

// UserTextForModel combines Content and Attachments into one user message body for the LLM.
func UserTextForModel(m *InboundMessage) string {
	if m == nil {
		return ""
	}
	var b strings.Builder
	if c := strings.TrimSpace(m.Content); c != "" {
		b.WriteString(c)
	}
	for _, a := range m.Attachments {
		body := strings.TrimSpace(a.Text)
		if body == "" {
			continue
		}
		if b.Len() > 0 {
			b.WriteString("\n\n")
		}
		fmt.Fprintf(&b, "### Attached file: %s", strings.TrimSpace(a.Filename))
		if mt := strings.TrimSpace(a.MIME); mt != "" {
			fmt.Fprintf(&b, " (%s)", mt)
		}
		b.WriteString("\n\n")
		b.WriteString(body)
	}
	return strings.TrimSpace(b.String())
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
