package memory

import (
	"context"
	"database/sql"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"time"

	_ "modernc.org/sqlite" // registers the "sqlite" driver

	"offdev/micro-agent-go/internal/core"
)

// EmbedFunc generates a semantic embedding vector for text.
// It is called by SQLiteStore.Save (for new entries) and SQLiteStore.Search (for the query).
// If nil, the store operates without vector search.
type EmbedFunc func(ctx context.Context, text string) ([]float32, error)

// SQLiteStore is a persistent core.MemoryStore backed by SQLite.
//
// Embeddings are stored as IEEE 754 little-endian float32 BLOBs.
// Vector search is O(n) in-process cosine similarity; suitable for the memory sizes
// expected in v0.1. A proper ANN index (e.g. sqlite-vss) can replace this in a later
// milestone without changing the interface.
//
// SQLiteStore is safe for concurrent use via database/sql connection pooling.
type SQLiteStore struct {
	db    *sql.DB
	embed EmbedFunc // nil = text search only
}

// NewSQLiteStore opens (or creates) a SQLite database at path and applies the schema.
// embed may be nil; when nil, Search uses substring matching instead of vector similarity.
func NewSQLiteStore(path string, embed EmbedFunc) (*SQLiteStore, error) {
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, fmt.Errorf("memory: open sqlite: %w", err)
	}

	// Single-writer mode is sufficient for the current deployment profile (one process).
	db.SetMaxOpenConns(1)

	if err := applySchema(db); err != nil {
		db.Close()
		return nil, err
	}

	return &SQLiteStore{db: db, embed: embed}, nil
}

// Close releases the database connection.
func (s *SQLiteStore) Close() error {
	return s.db.Close()
}

func applySchema(db *sql.DB) error {
	const schema = `
CREATE TABLE IF NOT EXISTS memories (
    key       TEXT    PRIMARY KEY,
    content   TEXT    NOT NULL,
    embedding BLOB,
    tags      TEXT    NOT NULL DEFAULT '[]',
    ts        INTEGER NOT NULL,
    agent_id  TEXT    NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS memories_ts ON memories(ts);
`
	_, err := db.Exec(schema)
	if err != nil {
		return fmt.Errorf("memory: apply schema: %w", err)
	}
	return nil
}

// Save stores or updates a memory entry. If embed is configured and value.Embedding is nil,
// the embedding is generated automatically from value.Content.
// When the embed call fails the entry is saved without a vector; text search remains functional.
func (s *SQLiteStore) Save(ctx context.Context, key string, value core.Memory) error {
	if s.embed != nil && len(value.Embedding) == 0 {
		if vec, err := s.embed(ctx, value.Content); err == nil {
			value.Embedding = vec
		}
	}

	tagsJSON, err := json.Marshal(value.Tags)
	if err != nil {
		return fmt.Errorf("memory: marshal tags: %w", err)
	}

	if value.Timestamp.IsZero() {
		value.Timestamp = time.Now()
	}

	var embBlob []byte
	if len(value.Embedding) > 0 {
		embBlob = encodeEmbedding(value.Embedding)
	}

	const q = `
INSERT INTO memories (key, content, embedding, tags, ts, agent_id)
VALUES (?, ?, ?, ?, ?, ?)
ON CONFLICT(key) DO UPDATE SET
    content   = excluded.content,
    embedding = excluded.embedding,
    tags      = excluded.tags,
    ts        = excluded.ts,
    agent_id  = excluded.agent_id
`
	_, err = s.db.ExecContext(ctx, q,
		key, value.Content, embBlob, string(tagsJSON),
		value.Timestamp.UnixMilli(), value.AgentID,
	)
	return err
}

// Get retrieves a memory entry by exact key. Returns nil, nil when not found.
func (s *SQLiteStore) Get(ctx context.Context, key string) (*core.Memory, error) {
	const q = `SELECT content, embedding, tags, ts, agent_id FROM memories WHERE key = ?`
	row := s.db.QueryRowContext(ctx, q, key)

	var (
		content string
		embBlob []byte
		tagsStr string
		tsMs    int64
		agentID string
	)
	if err := row.Scan(&content, &embBlob, &tagsStr, &tsMs, &agentID); err != nil {
		if err == sql.ErrNoRows {
			return nil, nil
		}
		return nil, fmt.Errorf("memory: get %q: %w", key, err)
	}

	mem := &core.Memory{
		Key:       key,
		Content:   content,
		Embedding: decodeEmbedding(embBlob),
		Timestamp: time.UnixMilli(tsMs),
		AgentID:   agentID,
	}
	_ = json.Unmarshal([]byte(tagsStr), &mem.Tags)
	return mem, nil
}

// Search returns up to topK memory entries most relevant to query.
// When an EmbedFunc is configured, relevance is cosine similarity of embeddings.
// Otherwise it falls back to SQLite LIKE substring matching ordered by recency.
func (s *SQLiteStore) Search(ctx context.Context, query string, topK int) ([]core.Memory, error) {
	if s.embed != nil {
		return s.vectorSearch(ctx, query, topK)
	}
	return s.textSearch(ctx, query, topK)
}

// Delete removes a memory entry by key. No-op when the key does not exist.
func (s *SQLiteStore) Delete(ctx context.Context, key string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM memories WHERE key = ?`, key)
	return err
}

// vectorSearch generates a query embedding and returns top-K by cosine similarity.
// O(n) — loads all rows with non-null embeddings into memory.
// Falls back to textSearch when the embed call fails (e.g. model does not support embeddings).
func (s *SQLiteStore) vectorSearch(ctx context.Context, query string, topK int) ([]core.Memory, error) {
	queryVec, err := s.embed(ctx, query)
	if err != nil {
		return s.textSearch(ctx, query, topK)
	}

	const q = `SELECT key, content, embedding, tags, ts, agent_id FROM memories WHERE embedding IS NOT NULL`
	rows, err := s.db.QueryContext(ctx, q)
	if err != nil {
		return nil, fmt.Errorf("memory: vector search: %w", err)
	}
	defer rows.Close()

	type scored struct {
		mem   core.Memory
		score float32
	}
	var candidates []scored

	for rows.Next() {
		var (
			key, content, tagsStr, agentID string
			embBlob                        []byte
			tsMs                           int64
		)
		if err := rows.Scan(&key, &content, &embBlob, &tagsStr, &tsMs, &agentID); err != nil {
			return nil, fmt.Errorf("memory: scan: %w", err)
		}
		vec := decodeEmbedding(embBlob)
		if len(vec) == 0 {
			continue
		}

		mem := core.Memory{
			Key:       key,
			Content:   content,
			Embedding: vec,
			Timestamp: time.UnixMilli(tsMs),
			AgentID:   agentID,
		}
		_ = json.Unmarshal([]byte(tagsStr), &mem.Tags)

		candidates = append(candidates, scored{mem: mem, score: cosine(queryVec, vec)})
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("memory: vector search rows: %w", err)
	}

	sort.Slice(candidates, func(i, j int) bool {
		return candidates[i].score > candidates[j].score
	})

	if topK > 0 && len(candidates) > topK {
		candidates = candidates[:topK]
	}

	results := make([]core.Memory, len(candidates))
	for i, c := range candidates {
		results[i] = c.mem
	}
	return results, nil
}

// textSearch performs a SQLite LIKE substring search ordered by recency.
func (s *SQLiteStore) textSearch(ctx context.Context, query string, topK int) ([]core.Memory, error) {
	const q = `
SELECT key, content, embedding, tags, ts, agent_id
FROM memories
WHERE content LIKE ?
ORDER BY ts DESC
LIMIT ?
`
	rows, err := s.db.QueryContext(ctx, q, "%"+query+"%", topK)
	if err != nil {
		return nil, fmt.Errorf("memory: text search: %w", err)
	}
	defer rows.Close()

	var results []core.Memory
	for rows.Next() {
		var (
			key, content, tagsStr, agentID string
			embBlob                        []byte
			tsMs                           int64
		)
		if err := rows.Scan(&key, &content, &embBlob, &tagsStr, &tsMs, &agentID); err != nil {
			return nil, fmt.Errorf("memory: scan: %w", err)
		}
		mem := core.Memory{
			Key:       key,
			Content:   content,
			Embedding: decodeEmbedding(embBlob),
			Timestamp: time.UnixMilli(tsMs),
			AgentID:   agentID,
		}
		_ = json.Unmarshal([]byte(tagsStr), &mem.Tags)
		results = append(results, mem)
	}
	return results, rows.Err()
}

// cosine returns the cosine similarity of two equal-length vectors.
// Returns 0 for zero-length or mismatched vectors.
func cosine(a, b []float32) float32 {
	if len(a) != len(b) || len(a) == 0 {
		return 0
	}
	var dot, normA, normB float32
	for i := range a {
		dot += a[i] * b[i]
		normA += a[i] * a[i]
		normB += b[i] * b[i]
	}
	if normA == 0 || normB == 0 {
		return 0
	}
	return dot / (float32(math.Sqrt(float64(normA))) * float32(math.Sqrt(float64(normB))))
}

// encodeEmbedding serialises a float32 slice as IEEE 754 little-endian bytes.
func encodeEmbedding(v []float32) []byte {
	b := make([]byte, len(v)*4)
	for i, f := range v {
		binary.LittleEndian.PutUint32(b[i*4:], math.Float32bits(f))
	}
	return b
}

// decodeEmbedding deserialises IEEE 754 little-endian bytes to a float32 slice.
func decodeEmbedding(b []byte) []float32 {
	if len(b) == 0 || len(b)%4 != 0 {
		return nil
	}
	v := make([]float32, len(b)/4)
	for i := range v {
		v[i] = math.Float32frombits(binary.LittleEndian.Uint32(b[i*4:]))
	}
	return v
}
