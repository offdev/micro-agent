// Package cli implements a readline-based interactive terminal Channel.
package cli

import (
	"context"
	"fmt"
	"io"
	"os"

	"github.com/chzyer/readline"

	"offdev/micro-agent-go/internal/channel"
)

const sessionID = "cli"

// Channel is a readline-based interactive terminal that implements channel.Channel.
// It supports input history, line editing, and ANSI-colored output.
type Channel struct {
	rl *readline.Instance
}

// New creates a Channel with the given prompt string (e.g. "ua> ").
func New(prompt string) (*Channel, error) {
	rl, err := readline.NewEx(&readline.Config{
		Prompt:          prompt,
		HistoryFile:     os.ExpandEnv("$HOME/.micro-agent/history"),
		InterruptPrompt: "^C",
		EOFPrompt:       "exit",
	})
	if err != nil {
		return nil, fmt.Errorf("cli: readline init: %w", err)
	}
	return &Channel{rl: rl}, nil
}

// ID returns the fixed session identifier for CLI sessions.
func (c *Channel) ID() string { return sessionID }

// Receive blocks until the user submits a line. Returns context.Canceled on EOF or ^C.
func (c *Channel) Receive(_ context.Context) (*channel.InboundMessage, error) {
	line, err := c.rl.Readline()
	if err != nil {
		if err == io.EOF || err == readline.ErrInterrupt {
			return nil, context.Canceled
		}
		return nil, fmt.Errorf("cli: readline: %w", err)
	}
	return &channel.InboundMessage{SessionID: sessionID, Content: line}, nil
}

// Send writes the message content followed by a newline to stdout.
func (c *Channel) Send(_ context.Context, msg *channel.OutboundMessage) error {
	fmt.Println(msg.Content)
	return nil
}

// Stream writes each string chunk to stdout as it arrives, flushing after each write.
// A trailing newline is written after the stream closes.
func (c *Channel) Stream(ctx context.Context, chunks <-chan string) error {
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case chunk, ok := <-chunks:
			if !ok {
				fmt.Println()
				return nil
			}
			fmt.Print(chunk)
			os.Stdout.Sync()
		}
	}
}

// Close releases readline resources.
func (c *Channel) Close() error {
	return c.rl.Close()
}
