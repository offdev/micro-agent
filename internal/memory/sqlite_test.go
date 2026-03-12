package memory

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"offdev/micro-agent-go/internal/core"
)

func TestSQLiteStoreSearchTagFilter(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "mem.db")
	store, err := NewSQLiteStore(dbPath, nil)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	ctx := context.Background()

	// Save entries with different tags.
	now := time.Now()
	for key, tags := range map[string][]string{
		"k1": {"a"},
		"k2": {"b"},
		"k3": {"a", "b"},
	} {
		err := store.Save(ctx, key, core.Memory{Content: "x", Tags: tags, Timestamp: now})
		if err != nil {
			t.Fatalf("Save %q: %v", key, err)
		}
	}

	// Search with no tag filter: all three.
	all, err := store.Search(ctx, "x", 10, nil)
	if err != nil {
		t.Fatalf("Search nil opts: %v", err)
	}
	if len(all) != 3 {
		t.Errorf("Search nil opts: expected 3 results, got %d", len(all))
	}

	// Search with TagsInclude ["a"]: k1 and k3.
	aOnly, err := store.Search(ctx, "x", 10, &core.SearchOptions{TagsInclude: []string{"a"}})
	if err != nil {
		t.Fatalf("Search tags=a: %v", err)
	}
	if len(aOnly) != 2 {
		t.Errorf("Search tags=a: expected 2 results, got %d", len(aOnly))
	}
	keys := make(map[string]bool)
	for _, m := range aOnly {
		keys[m.Key] = true
	}
	if !keys["k1"] || !keys["k3"] || keys["k2"] {
		t.Errorf("Search tags=a: expected k1 and k3, got keys %v", keys)
	}

	// Search with TagsInclude ["c"]: none.
	cOnly, err := store.Search(ctx, "x", 10, &core.SearchOptions{TagsInclude: []string{"c"}})
	if err != nil {
		t.Fatalf("Search tags=c: %v", err)
	}
	if len(cOnly) != 0 {
		t.Errorf("Search tags=c: expected 0 results, got %d", len(cOnly))
	}
}
