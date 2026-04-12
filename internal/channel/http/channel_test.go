package http

import (
	"bytes"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestDecodeChatRequest(t *testing.T) {
	tests := []struct {
		name    string
		body    string
		wantErr bool
	}{
		{
			name:    "valid",
			body:    `{"session_id":"abc","message":"hello"}`,
			wantErr: false,
		},
		{
			name:    "missing session",
			body:    `{"session_id":" ","message":"hello"}`,
			wantErr: true,
		},
		{
			name:    "missing message",
			body:    `{"session_id":"abc","message":"  "}`,
			wantErr: true,
		},
		{
			name:    "unknown field rejected",
			body:    `{"session_id":"abc","message":"hello","x":1}`,
			wantErr: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := decodeChatRequest(strings.NewReader(tt.body))
			if (err != nil) != tt.wantErr {
				t.Fatalf("decodeChatRequest() error = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
}

func TestSetSSEHeaders(t *testing.T) {
	rec := httptest.NewRecorder()
	setSSEHeaders(rec)
	res := rec.Result()
	if got := res.Header.Get(headerContentType); got != contentTypeSSE {
		t.Fatalf("Content-Type = %q, want %q", got, contentTypeSSE)
	}
	if got := res.Header.Get(headerCacheControl); got != "no-cache" {
		t.Fatalf("Cache-Control = %q, want no-cache", got)
	}
	if got := res.Header.Get(headerConnection); got != "keep-alive" {
		t.Fatalf("Connection = %q, want keep-alive", got)
	}
}

func TestWriteSSEEvent(t *testing.T) {
	var buf bytes.Buffer
	writeSSEEvent(&buf, "delta", "line1\nline2")
	got := buf.String()
	want := "event: delta\ndata: line1\ndata: line2\n\n"
	if got != want {
		t.Fatalf("writeSSEEvent() = %q, want %q", got, want)
	}
}
