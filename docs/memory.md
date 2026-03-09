# memory — Session and Long-Term Memory

**Package path:** `offdev/micro-agent-go/internal/memory`  
**Last updated:** 2026-03-09  
**Milestone:** 1 (Foundation)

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
system message (first message with `Role == RoleSystem`) is always preserved. Context compaction
(summarization) is a v0.4 feature.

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

Pass `nil` as the `EmbedFunc` to operate without vector search. In that mode, `Search` falls
back to SQLite `LIKE` substring matching ordered by recency.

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

### EmbedFunc

```go
type EmbedFunc func(ctx context.Context, text string) ([]float32, error)
```

`llamacpp.Provider.Embed` satisfies this signature and calls `POST /v1/embeddings` on the
llama-server sidecar.
