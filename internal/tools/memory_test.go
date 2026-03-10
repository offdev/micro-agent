package tools_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"offdev/micro-agent-go/internal/memory"
	"offdev/micro-agent-go/internal/tools"
)

// TestMemoryTools exercises memory_save, memory_search, and memory_delete
// against a real SQLiteStore to satisfy the integration-test acceptance criterion.
func TestMemoryTools(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "mem.db")
	store, err := memory.NewSQLiteStore(dbPath, nil) // no embeddings — text search only
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer os.Remove(dbPath)

	ctx := context.Background()

	saveTool := tools.NewMemorySave(store)
	searchTool := tools.NewMemorySearch(store)
	deleteTool := tools.NewMemoryDelete(store)

	// ---- memory_save --------------------------------------------------------
	saveParams, _ := json.Marshal(map[string]any{
		"key":     "test-key",
		"content": "The capital of France is Paris.",
		"tags":    []string{"geography"},
	})
	saveResult, err := saveTool.Execute(ctx, saveParams)
	if err != nil {
		t.Fatalf("memory_save: %v", err)
	}
	if saveResult == "" {
		t.Error("memory_save: expected non-empty result")
	}
	t.Logf("memory_save result: %s", saveResult)

	// ---- memory_search -------------------------------------------------------
	searchParams, _ := json.Marshal(map[string]any{
		"query": "France",
		"top_k": 5,
	})
	searchResult, err := searchTool.Execute(ctx, searchParams)
	if err != nil {
		t.Fatalf("memory_search: %v", err)
	}
	if searchResult == "no matching memories found" {
		t.Error("memory_search: expected to find the saved entry")
	}
	t.Logf("memory_search result: %s", searchResult)

	// ---- memory_delete -------------------------------------------------------
	deleteParams, _ := json.Marshal(map[string]any{
		"key": "test-key",
	})
	deleteResult, err := deleteTool.Execute(ctx, deleteParams)
	if err != nil {
		t.Fatalf("memory_delete: %v", err)
	}
	if deleteResult == "" {
		t.Error("memory_delete: expected non-empty result")
	}
	t.Logf("memory_delete result: %s", deleteResult)

	// Confirm deletion.
	searchAfterDelete, err := searchTool.Execute(ctx, searchParams)
	if err != nil {
		t.Fatalf("memory_search after delete: %v", err)
	}
	if searchAfterDelete != "no matching memories found" {
		t.Errorf("memory_search after delete: expected no results, got: %s", searchAfterDelete)
	}
}

// TestMemoryToolValidation checks that tools reject invalid parameters.
func TestMemoryToolValidation(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "mem.db")
	store, err := memory.NewSQLiteStore(dbPath, nil)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}

	ctx := context.Background()
	saveTool := tools.NewMemorySave(store)
	searchTool := tools.NewMemorySearch(store)
	deleteTool := tools.NewMemoryDelete(store)

	missingKey, _ := json.Marshal(map[string]any{"content": "value"})
	if _, err := saveTool.Execute(ctx, missingKey); err == nil {
		t.Error("memory_save: expected error for missing key")
	}

	missingQuery, _ := json.Marshal(map[string]any{})
	if _, err := searchTool.Execute(ctx, missingQuery); err == nil {
		t.Error("memory_search: expected error for missing query")
	}

	missingDeleteKey, _ := json.Marshal(map[string]any{})
	if _, err := deleteTool.Execute(ctx, missingDeleteKey); err == nil {
		t.Error("memory_delete: expected error for missing key")
	}
}
