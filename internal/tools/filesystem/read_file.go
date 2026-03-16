package filesystem

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"

	"offdev/micro-agent-go/internal/core"
)

// readFileTool implements the read_file tool.
type readFileTool struct{}

// NewReadFile returns a tool that reads and returns the contents of a file.
func NewReadFile() core.Tool { return readFileTool{} }

func (readFileTool) Name() string {
	return "read_file"
}

func (readFileTool) Description() string {
	return "Read file contents. Use optional offset and max_bytes to read large files in chunks."
}

func (readFileTool) Schema() json.RawMessage {
	return json.RawMessage(`{
		"type": "object",
		"properties": {
			"path": {"type": "string", "description": "Absolute or relative path to the file."},
			"offset": {"type": "integer", "description": "Byte offset to start reading from. Omit to read from start."},
			"max_bytes": {"type": "integer", "description": "Maximum bytes to return. Omit for no limit. Use with offset to read large files in chunks."}
		},
		"required": ["path"]
	}`)
}

func (readFileTool) Execute(_ context.Context, params json.RawMessage) (string, error) {
	var p struct {
		Path     string `json:"path"`
		Offset   int64  `json:"offset"`
		MaxBytes int64  `json:"max_bytes"`
	}
	if err := json.Unmarshal(params, &p); err != nil {
		return "", fmt.Errorf("read_file: parse params: %w", err)
	}
	if p.Path == "" {
		return "", fmt.Errorf("read_file: path is required")
	}
	if p.Offset < 0 || p.MaxBytes < 0 {
		return "", fmt.Errorf("read_file: offset and max_bytes must be non-negative")
	}

	if p.Offset == 0 && p.MaxBytes == 0 {
		data, err := os.ReadFile(p.Path)
		if err != nil {
			return "", fmt.Errorf("read_file: %w", err)
		}
		return string(data), nil
	}

	f, err := os.Open(p.Path)
	if err != nil {
		return "", fmt.Errorf("read_file: %w", err)
	}
	defer f.Close()

	info, err := f.Stat()
	if err != nil {
		return "", fmt.Errorf("read_file: stat: %w", err)
	}
	if p.Offset >= info.Size() {
		return "", nil
	}
	if _, err := f.Seek(p.Offset, io.SeekStart); err != nil {
		return "", fmt.Errorf("read_file: seek: %w", err)
	}

	toRead := info.Size() - p.Offset
	if p.MaxBytes > 0 && toRead > p.MaxBytes {
		toRead = p.MaxBytes
	}

	const maxChunk = 1 << 20
	if toRead > maxChunk {
		toRead = maxChunk
	}

	data := make([]byte, toRead)
	n, err := io.ReadFull(f, data)
	if err != nil && err != io.EOF && err != io.ErrUnexpectedEOF {
		return "", fmt.Errorf("read_file: read: %w", err)
	}
	data = data[:n]
	msg := string(data)
	if int64(n) < info.Size()-p.Offset {
		msg += fmt.Sprintf("\n...(truncated, file total %d bytes, showing %d bytes from offset %d)", info.Size(), n, p.Offset)
	}
	return msg, nil
}

