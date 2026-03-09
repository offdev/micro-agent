# channel — Channel Interface and CLI Implementation

**Package path:** `offdev/micro-agent-go/internal/channel`, `offdev/micro-agent-go/internal/channel/cli`  
**Last updated:** 2026-03-09  
**Milestone:** 1 (Foundation)

---

## Overview

A `Channel` is any input/output surface that can exchange messages with the agent runtime.
Adding a new channel (Telegram, cron, Slack) requires only implementing the `Channel` interface.

---

## Channel Interface

```go
type Channel interface {
    ID() string
    Receive(ctx context.Context) (*InboundMessage, error)
    Send(ctx context.Context, msg *OutboundMessage) error
    Stream(ctx context.Context, chunks <-chan string) error
    Close() error
}
```

### InboundMessage / OutboundMessage

```go
type InboundMessage struct {
    SessionID string // identifies the conversation session
    Content   string
}

type OutboundMessage struct {
    SessionID string
    Content   string
}
```

---

## CLI Channel (`internal/channel/cli`)

A readline-based interactive terminal channel. Single session ID (`"cli"`).

```go
ch, err := cli.New("ua> ")
defer ch.Close()

msg, err := ch.Receive(ctx)   // blocks until user hits Enter; returns context.Canceled on ^C / EOF
ch.Send(ctx, &channel.OutboundMessage{Content: "Hello!"})
ch.Stream(ctx, chunkChan)     // writes chunks to stdout as they arrive, flushes each write
```

**History:** Input history is persisted to `~/.micro-agent/history` (readline default).

**Interrupt:** `^C` returns `context.Canceled` from `Receive`. `EOF` does the same.

**Stream:** Writes each `string` chunk from the channel to stdout without buffering, followed by
a trailing newline when the chunks channel closes.

---

## Adding a Custom Channel

```go
type MyChannel struct { /* ... */ }
func (c *MyChannel) ID() string { return "my-channel" }
func (c *MyChannel) Receive(ctx context.Context) (*channel.InboundMessage, error) { /* ... */ }
func (c *MyChannel) Send(ctx context.Context, msg *channel.OutboundMessage) error { /* ... */ }
func (c *MyChannel) Stream(ctx context.Context, chunks <-chan string) error       { /* ... */ }
func (c *MyChannel) Close() error                                                  { /* ... */ }
```
