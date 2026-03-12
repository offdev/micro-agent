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

## SQLiteStore

Implements `core.MemoryStore`. Uses `modernc.org/sqlite` (CGo-free, transpiled SQLite) so the
binary remains a pure-Go, statically-linkable build.

### Schema

```sql
CREATE TABLE memories (
    key       TEXT    PRIMARY KEY,
    content   TEXT    NOT NULL,
    embedding BLOB,         -- IEEE 754 little-endian float32 array; NULL when no embedding
    tags      TEXT    NOT NULL DEFAULT '[]',  -- JSON array of strings
    ts        INTEGER NOT NULL,               -- Unix milliseconds
    agent_id  TEXT    NOT NULL DEFAULT ''
);
```

### Constructor

```go
store, err := memory.NewSQLiteStore(
    "~/.micro-agent/mem.db",
    provider.Embed,  // nil = text search only
)
```

The application uses `memory.OpenStore(path, embed)` to create the parent directory (if needed) and then open the store; use `OpenStore` when the path may not yet exist. Embeddings are **enabled by default** when the provider supplies `Embed`; set `MEMORY_EMBED=false` or `memory.embed: false` in config to disable (e.g. when the backend does not support `/v1/embeddings`).

Pass `nil` as the `EmbedFunc` to operate without vector search. In that mode, `Search` uses
SQLite FTS5 full-text search when available, falling back to `LIKE` substring matching ordered by recency.

### Vector Search

When an `EmbedFunc` is provided:
1. `Save` calls `embed(content)` automatically if `Memory.Embedding` is nil.
2. Embeddings are stored as IEEE 754 little-endian float32 BLOBs.
3. `Search` generates a query embedding, loads all rows with non-null embeddings, computes
   cosine similarity in-process, and returns the top-K results sorted by score.

**Complexity:** O(n) per search. Suitable for the memory sizes expected in v0.1. Replacing
with a proper ANN index is deferred to a later milestone.

**Note on sqlite-vss:** The PRD references `sqlite-vss`, a C extension incompatible with the
pure-Go build constraint. The in-process cosine similarity approach preserves the same interface
contract; the implementation can be swapped without API changes.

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
