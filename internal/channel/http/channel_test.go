package http

import (
	"bytes"
	"encoding/base64"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestDecodeChatRequest_JSON(t *testing.T) {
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
			name:    "missing message and attachments",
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
			req := httptest.NewRequest(http.MethodPost, "/api/chat", strings.NewReader(tt.body))
			req.Header.Set(headerContentType, contentTypeJSON)
			_, err := decodeChatRequest(req)
			if (err != nil) != tt.wantErr {
				t.Fatalf("decodeChatRequest() error = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
}

func TestDecodeChatRequest_JSON_attachmentOnly(t *testing.T) {
	b64 := base64.StdEncoding.EncodeToString([]byte("hello doc"))
	body := `{"session_id":"abc","message":"","attachments":[{"filename":"n.txt","data":"` + b64 + `"}]}`
	req := httptest.NewRequest(http.MethodPost, "/api/chat", strings.NewReader(body))
	req.Header.Set(headerContentType, contentTypeJSON)
	got, err := decodeChatRequest(req)
	if err != nil {
		t.Fatal(err)
	}
	if got.Message != "" {
		t.Fatalf("message = %q", got.Message)
	}
	if len(got.Attachments) != 1 || got.Attachments[0].Text != "hello doc" {
		t.Fatalf("attachments = %+v", got.Attachments)
	}
}

func TestDecodeChatRequest_JSON_imageAttachment(t *testing.T) {
	png := []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 0, 0, 0}
	b64 := base64.StdEncoding.EncodeToString(png)
	body := `{"session_id":"abc","message":"what is this","attachments":[{"filename":"x.png","mime_type":"image/png","data":"` + b64 + `"}]}`
	req := httptest.NewRequest(http.MethodPost, "/api/chat", strings.NewReader(body))
	req.Header.Set(headerContentType, contentTypeJSON)
	got, err := decodeChatRequest(req)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Attachments) != 1 || len(got.Attachments[0].Image) == 0 {
		t.Fatalf("attachments = %+v", got.Attachments)
	}
	if got.Attachments[0].MIME != "image/png" {
		t.Fatalf("mime = %q", got.Attachments[0].MIME)
	}
}

func TestDecodeChatRequest_multipart(t *testing.T) {
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	_ = w.WriteField("session_id", "sid1")
	_ = w.WriteField("message", "hi")
	fw, err := w.CreateFormFile("file", "doc.txt")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = fw.Write([]byte("file body"))
	_ = w.Close()

	req := httptest.NewRequest(http.MethodPost, "/api/chat", &buf)
	req.Header.Set(headerContentType, w.FormDataContentType())
	got, err := decodeChatRequest(req)
	if err != nil {
		t.Fatal(err)
	}
	if got.SessionID != "sid1" || got.Message != "hi" {
		t.Fatalf("got %+v", got)
	}
	if len(got.Attachments) != 1 || got.Attachments[0].Text != "file body" {
		t.Fatalf("attachments = %+v", got.Attachments)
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
