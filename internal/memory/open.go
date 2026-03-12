package memory

import (
	"context"
	"fmt"

	"github.com/milvus-io/milvus-sdk-go/v2/client"

	"offdev/micro-agent-go/internal/config"
	"offdev/micro-agent-go/internal/core"
)

// OpenStore constructs a Milvus-backed core.MemoryStore using connection details from cfg.
// When embed is nil, long-term memory is disabled and (nil, nil) is returned.
func OpenStore(cfg config.Config, embed EmbedFunc) (core.MemoryStore, error) {
	if embed == nil {
		return nil, nil
	}
	if cfg.MilvusAddr == "" {
		return nil, fmt.Errorf("memory: MilvusAddr is empty")
	}

	ctx := context.Background()
	cli, err := client.NewClient(ctx, client.Config{
		Address:  cfg.MilvusAddr,
		Username: cfg.MilvusUsername,
		Password: cfg.MilvusPassword,
	})
	if err != nil {
		return nil, fmt.Errorf("memory: connect milvus: %w", err)
	}

	store, err := newMilvusStore(ctx, cli, cfg.MilvusDBName, cfg.MilvusCollection, embed)
	if err != nil {
		_ = cli.Close()
		return nil, err
	}
	return store, nil
}

