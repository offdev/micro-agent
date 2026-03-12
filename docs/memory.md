# memory — Session and Long-Term Memory

**Package path:** `offdev/micro-agent-go/internal/memory`  
**Last updated:** 2026-03-12  
**Milestone:** 1 (Foundation), 4 (Context & Memory)

---

## Overview

The `memory` package provides two concrete storage implementations:

| Type | Purpose | Backend |
|------|---------|---------|
| `SessionStore` | In-memory conversation history per session | `sync.RWMutex` + `map` |
| `SQLiteStore` | Persistent long-term memory across sessions | `modernc.org/sqlite` (pure Go) |

Both are safe for concurrent use.

---

## SessionStore

Manages `*core.Conversation` objects keyed by session ID. Conversations are created on first
access and persist in memory for the lifetime of the process.

```go
store := memory.NewSessionStore(0)          // 0 = unlimited messages
conv  := store.GetOrCreate("chat-session-1")
store.Put("chat-session-1", conv)           // trims to maxMsgs if configured
store.Delete("chat-session-1")
```

**Sliding window:** When `maxMsgs > 0`, `Put` trims the oldest messages beyond the limit. The
system message (first message with `Role == RoleSystem`) is always preserved.

**System prompt loading:** At startup, `internal/app` builds the supervisor's system prompt from:

- `SYSTEM.md` — path is the parent of the configured workdir (e.g. `~/.micro-agent/SYSTEM.md`). If
  present, its content **replaces** the default fallback instructions; if absent, the fallback is used.
- `AGENTS.md` — path is the configured workdir (e.g. `~/.micro-agent/workdir/AGENTS.md`). If present,
  its content is **appended** to the system prompt (after SYSTEM.md or fallback). Example content
  lives under `examples/workdir/`.

**Context compaction:** Higher-level context compaction (truncate vs. summarize) is configured
via `internal/config` (nested JSON + env). See `docs/config.md`. Resolved values used by `internal/app`:

- `AGENT_MAX_MESSAGES` (env or `default.max_messages`): maximum messages per session; `0` = unlimited.
- `COMPACTION_STRATEGY` (env or `default.compaction_strategy`): `"truncate"` (default) or `"summarize"`.
- `COMPACTION_THRESHOLD` (env or `default.compaction_threshold`): token threshold; when unset or `<= 0`,
  the runtime uses `0.75 * AGENT_MAX_TOKENS`.

For the `"summarize"` strategy, the runtime:

1. Estimates token count as `len(content) / 4` per message.
2. When the estimate exceeds the threshold, preserves the system message and the most recent
   `N` messages (currently `N = 10`).
3. Summarizes the older middle slice into a single assistant message.
4. Stores the compacted conversation back via `SessionStore.Put`.

---

## Milvus-backed Long-Term Memory

Long-term memory is implemented as a `core.MemoryStore` backed by [Milvus](https://milvus.io),
accessed via the official Go client `github.com/milvus-io/milvus-sdk-go/v2`. SQLite is no longer
used for long-term memory; it remains only for cron tick persistence.

### Collection schema

The `MilvusStore` uses a single collection (default name `memories`) with fields:

```text
key        VarChar PRIMARY KEY  -- unique memory key
content    VarChar              -- stored text content
embedding  FloatVector          -- semantic embedding from EmbedFunc
tags       VarChar              -- JSON-encoded []string
ts         Int64                -- Unix milliseconds
agent_id   VarChar              -- optional agent identifier
```

String fields have bounded lengths (key/agent_id ≈ 256, content ≈ 8192, tags ≈ 2048) to keep the
schema efficient.

### Index and metric

On first use the store:

1. Probes the embedding dimension once via the configured `EmbedFunc`.
2. Creates the collection with a `FloatVector` `embedding` field at that dimension.
3. Creates a `FLAT` index on `embedding`.

Vector search uses the Milvus `COSINE` metric over this index. From the caller’s perspective
search remains O(1); Milvus is responsible for the actual ANN/scan complexity.

### Constructor and embedding flow

`internal/app` wires the store as:

```go
embed := provider.Embed // when MEMORY_EMBED is true
store, err := memory.OpenStore(cfg, embed)
```

- When `embed` is nil (e.g. `MEMORY_EMBED=false` or backend lacks `/v1/embeddings`), `OpenStore`
  returns `nil` and the agent runs without long-term memory.
- When `embed` is non-nil, `MilvusStore.Save` automatically calls `embed(content)` if
  `Memory.Embedding` is empty; embeddings are stored in the `embedding` vector field.

### Search and tag filtering

`Search(ctx, query, topK, opts)` works as follows:

1. Generate a query embedding via `EmbedFunc(query)`.
2. Call Milvus `Search` on the `embedding` field with metric `COSINE` and index `FLAT`.
3. Request `key`, `content`, `tags`, `ts`, and `agent_id` as output fields.
4. Reconstruct `[]core.Memory` from the result set.

When `opts.TagsInclude` is non-empty, the store performs client-side tag filtering:

- `tags` is stored as a JSON-encoded `[]string`.
- Results are restricted to memories whose decoded tag set intersects `opts.TagsInclude`.

The `memory_search` tool continues to expose tag filters via the optional `tags` parameter.

### Tag filtering

`Search(ctx, query, topK, opts)` accepts optional `*core.SearchOptions`. When `opts.TagsInclude` is
non-empty, results are restricted to memories that have at least one of those tags (stored in the
`tags` JSON array). The `memory_search` tool exposes this via an optional `tags` parameter.

### EmbedFunc

```go
type EmbedFunc func(ctx context.Context, text string) ([]float32, error)
```

`llamacpp.Provider.Embed` satisfies this signature and calls `POST /v1/embeddings` on the
llama-server sidecar.
