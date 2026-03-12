# channel — Channel Interface, Implementations, and Session Routing

**Package path:** `offdev/micro-agent-go/internal/channel`, `offdev/micro-agent-go/internal/channel/cli`,
`offdev/micro-agent-go/internal/channel/telegram`, `offdev/micro-agent-go/internal/channel/cron`  
**Last updated:** 2026-03-12  
**Milestone:** 1 (Foundation), 3 (Channels), 4 (Context & Memory), 6 (Thinking & Streaming)

---

## Overview

A `Channel` is any input/output surface that can exchange messages with the agent runtime.
Adding a new channel (Slack, Discord, gRPC) requires only implementing the `Channel` interface.

All channels fan messages into a shared goroutine pool in `internal/app`. The `SessionRouter` prevents
cross-channel session collisions by prefixing session keys with the channel ID.

---

## Channel Interface

```go
type StreamChunk struct {
    Content  string
    Thinking bool  // true = reasoning (display only); false = main reply
}

type Channel interface {
    ID() string
    Receive(ctx context.Context) (*InboundMessage, error)
    Send(ctx context.Context, msg *OutboundMessage) error
    Stream(ctx context.Context, chunks <-chan string) error
    StreamChunks(ctx context.Context, chunks <-chan StreamChunk) error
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
    ParseMode string // optional channel-specific formatting; Telegram ignores it and chooses parse_mode from content per message
}
```

---

## SessionRouter (`internal/channel`)

`SessionRouter` maps `(channelID, sessionID)` pairs to compound session keys, preventing
cross-channel session collisions when multiple channels share a single `SessionStore`.

```go
router := &channel.SessionRouter{}
key := router.Key("telegram", "12345678") // "telegram:12345678"
key := router.Key("cli", "cli")           // "cli:cli"
```

The `runMultiChannel` loop in `internal/app` calls `router.Key(ch.ID(), msg.SessionID)` for every
inbound message before looking up or creating the conversation in the `SessionStore`.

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

**Stream:** Writes each `string` chunk from the channel to stdout as they arrive, followed by
a trailing newline when the chunks channel closes.

**StreamChunks (thinking):** When the LLM streams thinking/reasoning (e.g. llama-server
`reasoning_content`), the app uses `StreamChunks`: thinking chunks are shown in dim grey
(256-color 240), main response in light grey (244). Two line breaks are inserted after
the thinking part ends and before the main response. Thinking is displayed only and is
not stored in session history. If the provider does not expose thinking, only content
chunks are sent and behaviour matches the single-stream case.

---

## Telegram Channel (`internal/channel/telegram`)

A long-polling Telegram Bot API channel. Session IDs are the numeric Telegram chat ID as a string.

```go
ch, err := telegram.New(os.Getenv("TELEGRAM_BOT_TOKEN"))
defer ch.Close()
```

**Polling:** A background goroutine calls `getUpdates` with `timeout=30` (long-polling). The
dedicated `http.Client` has a 35-second timeout to avoid premature cancellation. On transient
errors the goroutine waits 5 seconds before retrying. The update offset is advanced after each
successful response to prevent re-delivery.

**Session ID:** Set to `strconv.FormatInt(chat.id, 10)` from the incoming update.

**Send:** Calls `POST https://api.telegram.org/bot<token>/sendMessage`. Content is truncated to
4096 Unicode code points (Telegram's limit) if necessary. `parse_mode` is chosen per message from
the content (HTML if tags are present, else Markdown if markdown patterns are present, else plain).
Because Telegram legacy Markdown uses single `*` for bold and does not support ATX headings (`##`),
content that contains `**bold**` or `#`/`##` headings is converted to HTML (e.g. `<b>…</b>`) and sent
with `parse_mode` HTML so it renders correctly. `OutboundMessage.ParseMode` is ignored. Content is
sent as-is except when that conversion is applied (then it is escaped for HTML).

**SendTyping:** Calls `sendChatAction` with action `typing` for the given session (chat) ID.

**StreamChunks:** Drains the chunk stream and, while `StreamChunk.Thinking` is true, sends
"typing" chat actions at most once every 4 seconds. The session ID must be provided via
`context.WithValue(ctx, telegram.SessionIDKey, sessionID)` so typing is sent to the correct chat.
The app wires Telegram this way and feeds deltas (including thinking) into the chunk channel;
the final assistant reply is always sent via `Send` after the run completes.

**Buffer:** Inbound updates are buffered (capacity 64). When the buffer is full, updates are
dropped rather than blocking the poll loop.

**Close:** Cancels the polling goroutine context; all outstanding `Receive` calls unblock.

**Environment variables:**

| Variable | Description |
|---|---|
| `TELEGRAM_BOT_TOKEN` | Bot token; required to enable the channel |

---

## Cron / Heartbeat Channel (`internal/channel/cron`)

A periodic heartbeat channel for autonomous, headless agent operation. Fires a synthetic
`InboundMessage` at a fixed interval. Inspired by the OpenClaw autonomous agent pattern.

```go
ch, err := cron.New(
    "/path/to/mem.db",   // SQLite DB path for tick state persistence
    heartbeatContent,    // message content emitted on each tick
    time.Minute,         // tick interval; 0 defaults to 1 minute
)
defer ch.Close()
```

**Session ID:** Fixed as `"cron"`. With `SessionRouter`, the full key is `"cron:cron"`.

**Single-flight guard:** If the previous tick's handler goroutine is still running when the next
tick fires, the new tick is dropped rather than spawning a concurrent handler. Uses `sync.Mutex`.

**Persistence:** Tick state is stored in a `cron_ticks` SQLite table:

```sql
CREATE TABLE cron_ticks (
    schedule  TEXT    PRIMARY KEY,
    last_tick INTEGER NOT NULL DEFAULT 0
);
```

On each tick, the channel truncates the current time to the interval boundary and checks whether
`last_tick >= tickTime`. If already recorded, the tick is skipped. This prevents re-execution
after a process restart.

**Send / Stream:** Both are no-ops; the cron channel has no human recipient.

**Configuration:** Channel-related options are resolved by `internal/config` (nested JSON + env; see `docs/config.md`). Environment variables override file values. Used when building channels in `internal/app`:

| Variable | Description |
|---|---|
| `CRON_ENABLED` | `true` to enable the cron channel (default: `false`) |
| `HEARTBEAT_FILE` | Path to the heartbeat content file (default: `HEARTBEAT.md` in cwd) |
| `CRON_INTERVAL` | Tick interval as a Go duration string, e.g. `"5m"` (default: `"1m"`) |

**Heartbeat content:** When `HEARTBEAT_FILE` is set (or `HEARTBEAT.md` exists in cwd), its
content is used as the tick message. Otherwise a built-in fallback prompt is used.

---

## Runtime Modes

Mode is determined in `cmd/ua` (parseMode) and passed to `internal/app.Run`. Interactive vs daemon controls whether the CLI channel is started and where log output goes.

### Interactive (default when stdin is a TTY, or `--interactive`)

Starts the CLI channel plus any configured background channels (Telegram, cron). All channels
fan messages into the shared goroutine pool.

### Daemon (`--daemon`, or when stdin is not a TTY)

No CLI channel is started. Log output goes to both `os.Stderr` and the configured log file
simultaneously via `io.MultiWriter`. Designed for systemd or container deployments.

### Concurrency Model

Each channel runs its own `Receive` goroutine in `internal/app`. Messages are forwarded to a shared
`chan inboundEnvelope` (buffered at `workerPoolSize * 2`). A semaphore limits concurrent
agent invocations to `workerPoolSize = 8`. Context cancellation propagates into all goroutines
for clean shutdown on `SIGINT`/`SIGTERM`.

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

Register it in `internal/app/app.go`'s `Run()` alongside the existing channels.
