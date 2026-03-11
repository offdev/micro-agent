package memory

import (
	"fmt"
	"os"
	"path/filepath"
)

// OpenStore creates the parent directory of path (if needed), then opens a SQLiteStore.
// path must be an absolute or expanded path (e.g. from config); ~ is not expanded here.
// Caller is responsible for ensuring the process can write to the parent directory.
func OpenStore(path string, embed EmbedFunc) (*SQLiteStore, error) {
	if path == "" {
		return nil, fmt.Errorf("memory: path is empty")
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("memory: mkdir %s: %w", dir, err)
	}
	return NewSQLiteStore(path, embed)
}
