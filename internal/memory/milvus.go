package memory

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/milvus-io/milvus-sdk-go/v2/client"
	"github.com/milvus-io/milvus-sdk-go/v2/entity"

	"offdev/micro-agent-go/internal/core"
)

// EmbedFunc generates a semantic embedding vector for text.
// It is called by MilvusStore.Save (for new entries) and MilvusStore.Search (for the query).
// If nil, the store is not constructed (see OpenStore).
type EmbedFunc func(ctx context.Context, text string) ([]float32, error)

type milvusClient interface {
	UsingDatabase(ctx context.Context, dbName string) error
	HasCollection(ctx context.Context, collName string) (bool, error)
	CreateCollection(ctx context.Context, schema *entity.Schema, shardsNum int32, opts ...client.CreateCollectionOption) error
	LoadCollection(ctx context.Context, collName string, async bool, opts ...client.LoadCollectionOption) error
	CreateIndex(ctx context.Context, collName string, fieldName string, idx entity.Index, async bool, opts ...client.IndexOption) error
	Insert(ctx context.Context, collName string, partitionName string, columns ...entity.Column) (entity.Column, error)
	Upsert(ctx context.Context, collName string, partitionName string, columns ...entity.Column) (entity.Column, error)
	Query(ctx context.Context, collectionName string, partitionNames []string, expr string, outputFields []string, opts ...client.SearchQueryOptionFunc) (client.ResultSet, error)
	Search(ctx context.Context, collName string, partitions []string,
		expr string, outputFields []string, vectors []entity.Vector, vectorField string, metricType entity.MetricType, topK int,
		sp entity.SearchParam, opts ...client.SearchQueryOptionFunc) ([]client.SearchResult, error)
	Delete(ctx context.Context, collName string, partitionName string, expr string) error
	Close() error
}

type MilvusStore struct {
	client     milvusClient
	collection string
	embed      EmbedFunc
}

const (
	fieldKey       = "key"
	fieldContent   = "content"
	fieldEmbedding = "embedding"
	fieldTags      = "tags"
	fieldTS        = "ts"
	fieldAgentID   = "agent_id"

	defaultCollection = "memories"
	defaultShardNum   = int32(1)

	defaultKeyMaxLen     = int64(256)
	defaultContentMaxLen = int64(8192)
	defaultTagsMaxLen    = int64(2048)
	defaultAgentMaxLen   = int64(256)
)

func newMilvusStore(ctx context.Context, cli milvusClient, dbName, collection string, embed EmbedFunc) (*MilvusStore, error) {
	if embed == nil {
		return nil, fmt.Errorf("memory: embed func is nil")
	}
	if collection == "" {
		collection = defaultCollection
	}

	if dbName != "" {
		if err := cli.UsingDatabase(ctx, dbName); err != nil {
			return nil, fmt.Errorf("memory: use database %q: %w", dbName, err)
		}
	}

	if err := ensureCollection(ctx, cli, collection, embed); err != nil {
		return nil, err
	}

	if err := cli.LoadCollection(ctx, collection, false); err != nil {
		return nil, fmt.Errorf("memory: load collection %q: %w", collection, err)
	}

	return &MilvusStore{
		client:     cli,
		collection: collection,
		embed:      embed,
	}, nil
}

// NewForTest exposes a MilvusStore constructor for tests with a pre-wired client.
func NewForTest(ctx context.Context, cli milvusClient, dbName, collection string, embed EmbedFunc) (*MilvusStore, error) {
	return newMilvusStore(ctx, cli, dbName, collection, embed)
}

func ensureCollection(ctx context.Context, cli milvusClient, collection string, embed EmbedFunc) error {
	has, err := cli.HasCollection(ctx, collection)
	if err != nil {
		return fmt.Errorf("memory: check collection %q: %w", collection, err)
	}
	if has {
		return nil
	}

	// Probe embedding dimension once; failure disables long-term memory.
	vec, err := embed(ctx, "dimension probe")
	if err != nil {
		return fmt.Errorf("memory: probe embed dimension: %w", err)
	}
	dim := len(vec)
	if dim <= 0 {
		return fmt.Errorf("memory: invalid embedding dimension %d", dim)
	}

	schema := entity.NewSchema().
		WithName(collection).
		WithDescription("ua long-term memory").
		WithAutoID(false).
		WithDynamicFieldEnabled(false).
		WithField(
			entity.NewField().
				WithName(fieldKey).
				WithDataType(entity.FieldTypeVarChar).
				WithIsPrimaryKey(true).
				WithIsAutoID(false).
				WithMaxLength(defaultKeyMaxLen),
		).
		WithField(
			entity.NewField().
				WithName(fieldContent).
				WithDataType(entity.FieldTypeVarChar).
				WithMaxLength(defaultContentMaxLen),
		).
		WithField(
			entity.NewField().
				WithName(fieldEmbedding).
				WithDataType(entity.FieldTypeFloatVector).
				WithDim(int64(dim)),
		).
		WithField(
			entity.NewField().
				WithName(fieldTags).
				WithDataType(entity.FieldTypeVarChar).
				WithMaxLength(defaultTagsMaxLen),
		).
		WithField(
			entity.NewField().
				WithName(fieldTS).
				WithDataType(entity.FieldTypeInt64),
		).
		WithField(
			entity.NewField().
				WithName(fieldAgentID).
				WithDataType(entity.FieldTypeVarChar).
				WithMaxLength(defaultAgentMaxLen),
		)

	if err := cli.CreateCollection(ctx, schema, defaultShardNum); err != nil {
		return fmt.Errorf("memory: create collection %q: %w", collection, err)
	}

	index, err := entity.NewIndexFlat(entity.COSINE)
	if err != nil {
		return fmt.Errorf("memory: create index on %q: %w", fieldEmbedding, err)
	}
	if err := cli.CreateIndex(ctx, collection, fieldEmbedding, index, false); err != nil {
		return fmt.Errorf("memory: create index on %q: %w", fieldEmbedding, err)
	}

	return nil
}

// Save stores or updates a memory entry. Embeddings are generated automatically when missing.
func (s *MilvusStore) Save(ctx context.Context, key string, value core.Memory) error {
	if s.embed == nil {
		return fmt.Errorf("memory: embed func is nil")
	}
	if len(value.Embedding) == 0 {
		vec, err := s.embed(ctx, value.Content)
		if err != nil {
			return fmt.Errorf("memory: embed content: %w", err)
		}
		value.Embedding = vec
	}

	if value.Timestamp.IsZero() {
		value.Timestamp = time.Now()
	}

	tagsJSON, err := json.Marshal(value.Tags)
	if err != nil {
		return fmt.Errorf("memory: marshal tags: %w", err)
	}

	cols := []entity.Column{
		entity.NewColumnVarChar(fieldKey, []string{key}),
		entity.NewColumnVarChar(fieldContent, []string{value.Content}),
		entity.NewColumnFloatVector(fieldEmbedding, len(value.Embedding), [][]float32{value.Embedding}),
		entity.NewColumnVarChar(fieldTags, []string{string(tagsJSON)}),
		entity.NewColumnInt64(fieldTS, []int64{value.Timestamp.UnixMilli()}),
		entity.NewColumnVarChar(fieldAgentID, []string{value.AgentID}),
	}

	if _, err := s.client.Upsert(ctx, s.collection, "", cols...); err != nil {
		if isDimMismatchError(err) {
			return fmt.Errorf("memory: embedding dimension mismatch between collection %q and embedder: %w", s.collection, err)
		}

		// Fallback to Insert on older deployments without Upsert.
		if _, insertErr := s.client.Insert(ctx, s.collection, "", cols...); insertErr != nil {
			if isDimMismatchError(insertErr) {
				return fmt.Errorf("memory: embedding dimension mismatch between collection %q and embedder: %v / %w", s.collection, err, insertErr)
			}
			return fmt.Errorf("memory: upsert/insert: %v / %w", err, insertErr)
		}
	}
	return nil
}

// Get retrieves a memory entry by exact key. Returns nil, nil when not found.
func (s *MilvusStore) Get(ctx context.Context, key string) (*core.Memory, error) {
	expr := fmt.Sprintf("%s == \"%s\"", fieldKey, escapeString(key))
	fields := []string{fieldKey, fieldContent, fieldEmbedding, fieldTags, fieldTS, fieldAgentID}

	rs, err := s.client.Query(ctx, s.collection, nil, expr, fields)
	if err != nil {
		return nil, fmt.Errorf("memory: query %q: %w", key, err)
	}
	if rs.Len() == 0 {
		return nil, nil
	}

	keyCol := rs.GetColumn(fieldKey)
	contentCol := rs.GetColumn(fieldContent)
	embCol := rs.GetColumn(fieldEmbedding)
	tagsCol := rs.GetColumn(fieldTags)
	tsCol := rs.GetColumn(fieldTS)
	agentCol := rs.GetColumn(fieldAgentID)

	if keyCol == nil || contentCol == nil || embCol == nil || tagsCol == nil || tsCol == nil || agentCol == nil {
		return nil, fmt.Errorf("memory: missing columns in result")
	}

	keyVal, err := keyCol.Get(0)
	if err != nil {
		return nil, err
	}
	contentVal, err := contentCol.Get(0)
	if err != nil {
		return nil, err
	}
	embVal, err := embCol.Get(0)
	if err != nil {
		return nil, err
	}
	tagsVal, err := tagsCol.Get(0)
	if err != nil {
		return nil, err
	}
	tsVal, err := tsCol.Get(0)
	if err != nil {
		return nil, err
	}
	agentVal, err := agentCol.Get(0)
	if err != nil {
		return nil, err
	}

	mem := &core.Memory{
		Key:     keyVal.(string),
		Content: contentVal.(string),
		AgentID: agentVal.(string),
	}

	if fv, ok := embVal.([]float32); ok {
		mem.Embedding = fv
	}
	if s, ok := tagsVal.(string); ok && s != "" {
		_ = json.Unmarshal([]byte(s), &mem.Tags)
	}
	if iv, ok := tsVal.(int64); ok && iv > 0 {
		mem.Timestamp = time.UnixMilli(iv)
	}

	return mem, nil
}

// Search returns up to topK memory entries most relevant to query. opts may be nil.
func (s *MilvusStore) Search(ctx context.Context, query string, topK int, opts *core.SearchOptions) ([]core.Memory, error) {
	if s.embed == nil {
		return nil, fmt.Errorf("memory: embed func is nil")
	}
	if topK <= 0 {
		topK = 5
	}

	vec, err := s.embed(ctx, query)
	if err != nil {
		return nil, fmt.Errorf("memory: embed query: %w", err)
	}

	searchParams, err := entity.NewIndexFlatSearchParam()
	if err != nil {
		return nil, fmt.Errorf("memory: search params: %w", err)
	}
	results, err := s.client.Search(
		ctx,
		s.collection,
		nil,
		"",
		[]string{fieldKey, fieldContent, fieldTags, fieldTS, fieldAgentID},
		[]entity.Vector{entity.FloatVector(vec)},
		fieldEmbedding,
		entity.COSINE,
		topK,
		searchParams,
	)
	if err != nil {
		if isDimMismatchError(err) {
			return nil, fmt.Errorf("memory: search: embedding dimension mismatch between collection %q and embedder: %w", s.collection, err)
		}
		return nil, fmt.Errorf("memory: search: %w", err)
	}
	if len(results) == 0 || results[0].ResultCount == 0 {
		return nil, nil
	}

	rs := results[0].Fields
	keyCol := rs.GetColumn(fieldKey)
	contentCol := rs.GetColumn(fieldContent)
	tagsCol := rs.GetColumn(fieldTags)
	tsCol := rs.GetColumn(fieldTS)
	agentCol := rs.GetColumn(fieldAgentID)

	if keyCol == nil || contentCol == nil || tagsCol == nil || tsCol == nil || agentCol == nil {
		return nil, fmt.Errorf("memory: missing columns in search result")
	}

	n := rs.Len()
	raw := make([]core.Memory, 0, n)
	for i := 0; i < n; i++ {
		keyVal, err := keyCol.Get(i)
		if err != nil {
			return nil, err
		}
		contentVal, err := contentCol.Get(i)
		if err != nil {
			return nil, err
		}
		tagsVal, err := tagsCol.Get(i)
		if err != nil {
			return nil, err
		}
		tsVal, err := tsCol.Get(i)
		if err != nil {
			return nil, err
		}
		agentVal, err := agentCol.Get(i)
		if err != nil {
			return nil, err
		}

		mem := core.Memory{
			Key:     keyVal.(string),
			Content: contentVal.(string),
			AgentID: agentVal.(string),
		}
		if s, ok := tagsVal.(string); ok && s != "" {
			_ = json.Unmarshal([]byte(s), &mem.Tags)
		}
		if iv, ok := tsVal.(int64); ok && iv > 0 {
			mem.Timestamp = time.UnixMilli(iv)
		}
		raw = append(raw, mem)
	}

	// Apply tag filtering client-side to preserve existing semantics.
	if opts == nil || len(opts.TagsInclude) == 0 {
		return raw, nil
	}
	tagSet := make(map[string]struct{}, len(opts.TagsInclude))
	for _, t := range opts.TagsInclude {
		tagSet[t] = struct{}{}
	}

	filtered := raw[:0]
	for _, m := range raw {
		if tagsIntersect(m.Tags, tagSet) {
			filtered = append(filtered, m)
		}
	}
	if len(filtered) > topK {
		filtered = filtered[:topK]
	}
	return filtered, nil
}

// Delete removes a memory entry by key. No-op when the key does not exist.
func (s *MilvusStore) Delete(ctx context.Context, key string) error {
	expr := fmt.Sprintf("%s in [\"%s\"]", fieldKey, escapeString(key))
	if err := s.client.Delete(ctx, s.collection, "", expr); err != nil {
		return fmt.Errorf("memory: delete %q: %w", key, err)
	}
	return nil
}

// tagsIntersect returns true if at least one of tags is in set.
func tagsIntersect(tags []string, set map[string]struct{}) bool {
	for _, t := range tags {
		if _, ok := set[t]; ok {
			return true
		}
	}
	return false
}

func escapeString(s string) string {
	if s == "" {
		return s
	}
	buf := make([]byte, 0, len(s))
	for i := 0; i < len(s); i++ {
		if s[i] == '"' {
			buf = append(buf, '\\', '"')
			continue
		}
		buf = append(buf, s[i])
	}
	return string(buf)
}

func isDimMismatchError(err error) bool {
	if err == nil {
		return false
	}
	msg := err.Error()
	if msg == "" {
		return false
	}
	return strings.Contains(msg, "vector dimension mismatch") ||
		strings.Contains(msg, "params column embedding vector dim")
}
