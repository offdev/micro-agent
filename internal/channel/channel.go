// Package channel defines the Channel interface and its associated message types.
// A Channel is any input/output surface that can exchange messages with the agent runtime.
// CLI, HTTP, Telegram, and cron/heartbeat are first-class channels.
// Adding a new channel requires only implementing this interface.
package channel

import (
	"context"
	"fmt"
	"strings"

	"offdev/micro-agent-go/internal/core"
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

// Attachment is optional user file data for the model: extracted document text and/or
// raw image bytes for vision models.
type Attachment struct {
	// Filename is the original basename when known.
	Filename string
	// MIME is the reported content type when known (may be empty).
	MIME string
	// Text is UTF-8 plain text extracted for documents; empty when only Image is set.
	Text string
	// Image is raw raster image bytes (JPEG/PNG/GIF/WebP). When non-empty, Text is usually empty.
	Image []byte
}

// InboundMessage is a message received from a channel.
type InboundMessage struct {
	// SessionID identifies the conversation session this message belongs to.
	// For single-user channels (CLI), this is a fixed constant.
	SessionID string

	// Content is the text body of the message.
	Content string

	// Attachments are optional document text and/or image bytes (see Attachment).
	Attachments []Attachment
}

// UserTextForModel combines Content and Attachments into one user message body for the LLM
// (session transcript and text side of multimodal turns). Image attachments add a header line
// only; pixel data is sent separately via UserCoreMessage.Images.
func UserTextForModel(m *InboundMessage) string {
	if m == nil {
		return ""
	}
	var b strings.Builder
	if c := strings.TrimSpace(m.Content); c != "" {
		b.WriteString(c)
	}
	for _, a := range m.Attachments {
		if len(a.Image) > 0 {
			if b.Len() > 0 {
				b.WriteString("\n\n")
			}
			name := strings.TrimSpace(a.Filename)
			if name == "" {
				name = "image"
			}
			fmt.Fprintf(&b, "### Attached image: %s", name)
			if mt := strings.TrimSpace(a.MIME); mt != "" {
				fmt.Fprintf(&b, " (%s)", mt)
			}
		}
		if body := strings.TrimSpace(a.Text); body != "" {
			if b.Len() > 0 {
				b.WriteString("\n\n")
			}
			fname := strings.TrimSpace(a.Filename)
			if fname == "" {
				fname = "attachment"
			}
			fmt.Fprintf(&b, "### Attached file: %s", fname)
			if mt := strings.TrimSpace(a.MIME); mt != "" {
				fmt.Fprintf(&b, " (%s)", mt)
			}
			b.WriteString("\n\n")
			b.WriteString(body)
		}
	}
	return strings.TrimSpace(b.String())
}

// InboundHasUserInput reports whether the inbound turn carries text, document text, or images.
func InboundHasUserInput(m *InboundMessage) bool {
	if m == nil {
		return false
	}
	if strings.TrimSpace(m.Content) != "" {
		return true
	}
	for _, a := range m.Attachments {
		if len(a.Image) > 0 || strings.TrimSpace(a.Text) != "" {
			return true
		}
	}
	return false
}

// UserCoreMessage builds the core user message for this inbound turn (transcript text + vision images).
func UserCoreMessage(m *InboundMessage) core.Message {
	msg := core.Message{
		Role:    core.RoleUser,
		Content: UserTextForModel(m),
	}
	for _, a := range m.Attachments {
		if len(a.Image) == 0 {
			continue
		}
		mime := strings.TrimSpace(a.MIME)
		if mime == "" {
			mime = "image/png"
		}
		msg.Images = append(msg.Images, core.MessageImage{
			MIME: mime,
			Data: append([]byte(nil), a.Image...),
		})
	}
	return msg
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
