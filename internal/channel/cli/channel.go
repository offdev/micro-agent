// Package cli implements a readline-based interactive terminal Channel.
package cli

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/chzyer/readline"

	"offdev/micro-agent-go/internal/attachments"
	"offdev/micro-agent-go/internal/channel"
)

const (
	sessionID = "cli"
	ansiGrey  = "\033[38;5;244m"        // 256-color: light grey (main response)
	ansiWhite = "\033[38;5;255m"        // 256-color: white (thinking)
	ansiBlue  = "\033[38;2;12;136;195m" // 24-bit: #0C88C3 light blue (prompt)
	ansiReset = "\033[0m"
)

// Channel is a readline-based interactive terminal that implements channel.Channel.
// It supports input history, line editing, and ANSI-colored output.
//
// Receive blocks until the previous Send or Stream completes before drawing the
// prompt, so the prompt only appears after the agent response is fully on screen.
type Channel struct {
	rl           *readline.Instance
	cancelStdin  *readline.CancelableStdin // held so Close can unblock Terminal.ioloop
	respDone     chan struct{}             // capacity-1 semaphore; released by Send/Stream after output
	closeOnce    sync.Once
	pendingPaths []string // paths from /attach, consumed on next non-command line
}

// New creates a Channel with the given prompt string (e.g. "ua> ").
// The prompt is rendered in #0C88C3 light blue.
func New(prompt string) (*Channel, error) {
	// Keep a direct reference to CancelableStdin so we can close it on shutdown.
	// readline wraps it in an internal FillableStdin during Config.Init(), after
	// which Instance.Close() has no way to reach it — causing Terminal.ioloop to
	// block forever in buf.ReadRune() if it was kicked before shutdown.
	cs := readline.NewCancelableStdin(os.Stdin)
	rl, err := readline.NewEx(&readline.Config{
		Stdin:                  cs,
		Prompt:                 ansiBlue + prompt + ansiReset,
		DisableAutoSaveHistory: true,
		InterruptPrompt:        "^C",
		EOFPrompt:              "exit",
	})
	if err != nil {
		cs.Close()
		return nil, fmt.Errorf("cli: readline init: %w", err)
	}
	ch := &Channel{rl: rl, cancelStdin: cs, respDone: make(chan struct{}, 1)}
	ch.respDone <- struct{}{} // seed: first Receive may proceed immediately
	return ch, nil
}

// ID returns the fixed session identifier for CLI sessions.
func (c *Channel) ID() string { return sessionID }

// Receive blocks until the previous Send or Stream releases the semaphore, then
// draws the prompt and waits for user input. Empty lines are skipped without
// consuming the semaphore token, so the caller never sees blank content.
// Returns context.Canceled on EOF, ^C, or context cancellation.
func (c *Channel) Receive(ctx context.Context) (*channel.InboundMessage, error) {
	select {
	case <-ctx.Done():
		return nil, context.Canceled
	case <-c.respDone:
	}

	// When ctx is canceled while Readline() is active (raw mode, ISIG off, so
	// no SIGINT) we must unblock Runes() from outside. Inject io.EOF into
	// Operation.errchan (non-blocking) and close CancelableStdin to let
	// Terminal.ioloop exit buf.ReadRune(). We do NOT call Channel.Close() here
	// — that would hold the closeOnce lock while waiting for Terminal.ioloop,
	// deadlocking the deferred Close() in run().
	stop := make(chan struct{})
	defer close(stop)
	go func() {
		select {
		case <-ctx.Done():
			c.rl.Operation.Close() // sends io.EOF to errchan; non-blocking
			c.cancelStdin.Close()  // unblocks CancelableStdin.Read → Terminal.ioloop exits
		case <-stop:
		}
	}()

	for {
		line, err := c.rl.Readline()
		if err != nil {
			if err == io.EOF || err == readline.ErrInterrupt || ctx.Err() != nil {
				return nil, context.Canceled
			}
			return nil, fmt.Errorf("cli: readline: %w", err)
		}
		if line == "" {
			continue
		}
		trimmed := strings.TrimSpace(line)
		switch {
		case trimmed == "/attach":
			fmt.Fprintln(os.Stderr, "usage: /attach <path>")
			continue
		case strings.HasPrefix(trimmed, "/attach "):
			rest := strings.TrimSpace(trimmed[len("/attach "):])
			if rest == "" {
				fmt.Fprintln(os.Stderr, "usage: /attach <path>")
				continue
			}
			path := unquotePath(rest)
			c.pendingPaths = append(c.pendingPaths, path)
			fmt.Fprintf(os.Stderr, "attached %s (%d pending)\n", path, len(c.pendingPaths))
			continue
		default:
		}

		content := trimmed
		var atts []channel.Attachment
		paths := c.pendingPaths
		c.pendingPaths = nil
		for _, p := range paths {
			data, err := os.ReadFile(p)
			if err != nil {
				fmt.Fprintf(os.Stderr, "%s: %v\n", p, err)
				continue
			}
			name := filepath.Base(p)
			if im := attachments.ImageMIME(name, "", data); im != "" {
				atts = append(atts, channel.Attachment{Filename: name, MIME: im, Image: data})
				continue
			}
			txt, err := attachments.ExtractText(name, "", data)
			if err != nil {
				fmt.Fprintf(os.Stderr, "%s: %v\n", p, err)
				continue
			}
			atts = append(atts, channel.Attachment{Filename: name, Text: txt})
		}
		if !channel.InboundHasUserInput(&channel.InboundMessage{Content: content, Attachments: atts}) {
			continue
		}
		return &channel.InboundMessage{SessionID: sessionID, Content: content, Attachments: atts}, nil
	}
}

func unquotePath(s string) string {
	if len(s) >= 2 {
		if s[0] == '"' && s[len(s)-1] == '"' {
			return s[1 : len(s)-1]
		}
		if s[0] == '\'' && s[len(s)-1] == '\'' {
			return s[1 : len(s)-1]
		}
	}
	return s
}

// Send writes the message content in light grey followed by a newline to stdout,
// then releases the semaphore so the next Receive may draw the prompt.
func (c *Channel) Send(_ context.Context, msg *channel.OutboundMessage) error {
	defer func() { c.respDone <- struct{}{} }()
	fmt.Print(ansiWhite, msg.Content, ansiReset, "\n")
	os.Stdout.Sync()
	return nil
}

// StreamChunks writes each chunk to stdout: thinking in dim grey, main response in light grey.
// Two line breaks are inserted after the thinking part ends and before the main response.
// A trailing newline is written after the stream closes, then the semaphore is released.
func (c *Channel) StreamChunks(ctx context.Context, chunks <-chan channel.StreamChunk) error {
	defer func() { c.respDone <- struct{}{} }()
	var afterThinking bool
	for {
		select {
		case <-ctx.Done():
			fmt.Print(ansiReset)
			return ctx.Err()
		case chunk, ok := <-chunks:
			if !ok {
				fmt.Print(ansiReset, "\n")
				os.Stdout.Sync()
				return nil
			}
			if chunk.Thinking {
				afterThinking = true
				fmt.Print(ansiGrey, chunk.Content)
			} else {
				if afterThinking {
					fmt.Print(ansiReset, "\n\n")
					afterThinking = false
				}
				fmt.Print(ansiWhite, chunk.Content)
			}
			os.Stdout.Sync()
		}
	}
}

// Close releases readline resources. Safe to call more than once.
// Closes CancelableStdin first so Terminal.ioloop can exit buf.ReadRune()
// before Instance.Close() calls Terminal.Close() → t.wg.Wait().
func (c *Channel) Close() error {
	c.cancelStdin.Close() // idempotent; unblocks Terminal.ioloop if still reading
	var err error
	c.closeOnce.Do(func() { err = c.rl.Close() })
	return err
}
