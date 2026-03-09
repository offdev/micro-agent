package core

import (
	"context"
	"time"
)

// Memory is a single long-term memory entry persisted across sessions.
type Memory struct {
	// Key is the unique identifier for this entry. Used for exact-lookup and upsert.
	Key string

	// Content is the stored text.
	Content string

	// Embedding is the semantic vector for this entry.
	// Nil when the store was created without an embedding function.
	Embedding []float32

	// Tags are optional labels used for filtering.
	Tags []string

	// Timestamp is the creation or last-update time.
	Timestamp time.Time

	// AgentID identifies the agent that stored this entry.
	AgentID string
}

// MemoryStore is the interface for long-term persistent memory.
// Implementations must be safe for concurrent use.
type MemoryStore interface {
	// Save stores or updates a memory entry under key.
	Save(ctx context.Context, key string, value Memory) error

	// Get retrieves a memory entry by exact key. Returns nil, nil when not found.
	Get(ctx context.Context, key string) (*Memory, error)

	// Search returns up to topK memory entries most relevant to query.
	// When the store has an embedding function, relevance is cosine similarity.
	// Without one, relevance is SQLite full-text substring match.
	Search(ctx context.Context, query string, topK int) ([]Memory, error)

	// Delete removes a memory entry by key. No-op when the key does not exist.
	Delete(ctx context.Context, key string) error
}
