package llamacpp

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"offdev/micro-agent-go/internal/core"
)

func TestComplete_visionUserMessageJSON(t *testing.T) {
	var raw map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/chat/completions" {
			t.Fatalf("path %s", r.URL.Path)
		}
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(body, &raw); err != nil {
			t.Fatal(err)
		}
		_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"ok"}}],"usage":{"prompt_tokens":1,"completion_tokens":1}}`))
	}))
	defer srv.Close()

	p := New(srv.URL)
	_, err := p.Complete(context.Background(), &core.CompletionRequest{
		Model: "m",
		Messages: []core.Message{{
			Role:    core.RoleUser,
			Content: "describe",
			Images: []core.MessageImage{{
				MIME: "image/png",
				Data: []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'},
			}},
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	msgs, ok := raw["messages"].([]any)
	if !ok || len(msgs) == 0 {
		t.Fatalf("messages = %v", raw["messages"])
	}
	first, ok := msgs[0].(map[string]any)
	if !ok {
		t.Fatal("first message not object")
	}
	parts, ok := first["content"].([]any)
	if !ok || len(parts) < 2 {
		t.Fatalf("content = %#v", first["content"])
	}
	p0, ok := parts[0].(map[string]any)
	if !ok || p0["type"] != "text" {
		t.Fatalf("part0 = %#v", parts[0])
	}
	p1, ok := parts[1].(map[string]any)
	if !ok || p1["type"] != "image_url" {
		t.Fatalf("part1 = %#v", parts[1])
	}
}
