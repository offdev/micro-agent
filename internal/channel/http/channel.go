// Package http implements an HTTP channel with an embedded chat UI.
// It exposes a blocking JSON chat endpoint that streams SSE back to the caller.
package http

import (
	"context"
	"embed"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	stdhttp "net/http"
	"net/url"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"offdev/micro-agent-go/internal/attachments"
	"offdev/micro-agent-go/internal/channel"
)

const (
	channelID          = "http"
	inboundBuf         = 64
	defaultListenAddr  = "127.0.0.1:8765"
	defaultReqTimeout  = 5 * time.Minute
	shutdownTimeout    = 5 * time.Second
	maxJSONBodySize    = 1 << 20 // 1 MiB
	maxMultipartMemory = 8 << 20 // 8 MiB (multipart file uploads)
	headerContentType  = "Content-Type"
	headerCacheControl = "Cache-Control"
	headerConnection   = "Connection"
	headerAccelBuffer  = "X-Accel-Buffering"
	contentTypeSSE     = "text/event-stream"
	contentTypeJSON    = "application/json"
)

//go:embed static/*
var staticFS embed.FS

// contextKey is private to avoid key collisions.
type contextKey string

// SessionIDKey stores the session ID for StreamChunks/Send routing.
const SessionIDKey contextKey = "session_id"

// parsedChat is the normalized chat request (JSON or multipart).
type parsedChat struct {
	SessionID   string
	Message     string
	Attachments []channel.Attachment
}

type responseWaiter struct {
	w       stdhttp.ResponseWriter
	flusher stdhttp.Flusher
	done    chan struct{}

	mu   sync.Mutex
	once sync.Once
}

// Channel is an HTTP + UI channel implementation.
// One POST /api/chat request maps to one inbound message turn.
type Channel struct {
	server         *stdhttp.Server
	cancel         context.CancelFunc
	internalClosed <-chan struct{}
	msgs           chan *channel.InboundMessage
	requestTimeout time.Duration
	token          string

	waitersMu sync.RWMutex
	waiters   map[string]*responseWaiter

	sessionLocksMu sync.Mutex
	sessionLocks   map[string]*sync.Mutex
}

// New starts an HTTP server that serves the embedded UI and chat API.
// listenAddr defaults to 127.0.0.1:8765 when empty.
func New(listenAddr, token string) (*Channel, error) {
	if listenAddr == "" {
		listenAddr = defaultListenAddr
	}
	if _, err := url.Parse("http://" + listenAddr); err != nil {
		return nil, fmt.Errorf("http channel: invalid listen address %q: %w", listenAddr, err)
	}

	bgCtx, cancel := context.WithCancel(context.Background())
	ch := &Channel{
		msgs:           make(chan *channel.InboundMessage, inboundBuf),
		requestTimeout: defaultReqTimeout,
		token:          token,
		cancel:         cancel,
		internalClosed: bgCtx.Done(),
		waiters:        make(map[string]*responseWaiter),
		sessionLocks:   make(map[string]*sync.Mutex),
	}

	mux := stdhttp.NewServeMux()
	mux.HandleFunc("/api/chat", ch.handleChat)
	if err := ch.mountStatic(mux); err != nil {
		cancel()
		return nil, err
	}

	ch.server = &stdhttp.Server{
		Addr:              listenAddr,
		Handler:           mux,
		ReadHeaderTimeout: 10 * time.Second,
	}
	go func() {
		err := ch.server.ListenAndServe()
		if err != nil && !errors.Is(err, stdhttp.ErrServerClosed) {
			cancel()
		}
	}()
	return ch, nil
}

// ID returns the channel identifier.
func (c *Channel) ID() string { return channelID }

// Receive blocks until a request enqueues a new inbound message.
func (c *Channel) Receive(ctx context.Context) (*channel.InboundMessage, error) {
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-c.internalClosed:
		return nil, context.Canceled
	case msg := <-c.msgs:
		return msg, nil
	}
}

// Send finalizes an in-flight HTTP request.
// For HTTP, visible assistant output comes from StreamChunks; Send is used for turn completion and errors.
func (c *Channel) Send(_ context.Context, msg *channel.OutboundMessage) error {
	waiter := c.getWaiter(msg.SessionID)
	if waiter == nil {
		return nil
	}
	if strings.TrimSpace(msg.Content) != "" {
		c.writeEvent(waiter, "error", msg.Content)
	}
	c.writeEvent(waiter, "done", "")
	c.completeWaiter(msg.SessionID)
	return nil
}

// StreamChunks writes streamed deltas to the current request's SSE writer.
// The destination session ID must be set in ctx under SessionIDKey.
func (c *Channel) StreamChunks(ctx context.Context, chunks <-chan channel.StreamChunk) error {
	sessionID, _ := ctx.Value(SessionIDKey).(string)
	if sessionID == "" {
		for range chunks {
		}
		return nil
	}

	waiter := c.getWaiter(sessionID)
	if waiter == nil {
		for range chunks {
		}
		return nil
	}

	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case chunk, ok := <-chunks:
			if !ok {
				return nil
			}
			if chunk.Content == "" {
				continue
			}
			if chunk.Thinking {
				c.writeEvent(waiter, "thinking", chunk.Content)
				continue
			}
			c.writeEvent(waiter, "delta", chunk.Content)
		}
	}
}

// Close stops the HTTP server and unblocks pending requests.
func (c *Channel) Close() error {
	c.cancel()
	ctx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()

	err := c.server.Shutdown(ctx)
	c.waitersMu.Lock()
	for sessionID, waiter := range c.waiters {
		c.writeEvent(waiter, "error", "server shutting down")
		c.writeEvent(waiter, "done", "")
		waiter.once.Do(func() { close(waiter.done) })
		delete(c.waiters, sessionID)
	}
	c.waitersMu.Unlock()
	return err
}

func (c *Channel) mountStatic(mux *stdhttp.ServeMux) error {
	sub, err := fs.Sub(staticFS, "static")
	if err != nil {
		return fmt.Errorf("http channel: static files: %w", err)
	}
	mux.Handle("/", stdhttp.FileServer(stdhttp.FS(sub)))
	return nil
}

func (c *Channel) handleChat(w stdhttp.ResponseWriter, r *stdhttp.Request) {
	if r.Method != stdhttp.MethodPost {
		stdhttp.Error(w, "method not allowed", stdhttp.StatusMethodNotAllowed)
		return
	}
	if c.token != "" && r.Header.Get("X-UA-Token") != c.token {
		stdhttp.Error(w, "unauthorized", stdhttp.StatusUnauthorized)
		return
	}

	req, err := decodeChatRequest(r)
	if err != nil {
		stdhttp.Error(w, "invalid request: "+err.Error(), stdhttp.StatusBadRequest)
		return
	}

	unlock := c.lockSession(req.SessionID)
	defer unlock()

	flusher, ok := w.(stdhttp.Flusher)
	if !ok {
		stdhttp.Error(w, "streaming unsupported", stdhttp.StatusInternalServerError)
		return
	}
	setSSEHeaders(w)
	flusher.Flush()

	waiter := &responseWaiter{
		w:       w,
		flusher: flusher,
		done:    make(chan struct{}),
	}
	if !c.registerWaiter(req.SessionID, waiter) {
		stdhttp.Error(w, "session already busy", stdhttp.StatusConflict)
		return
	}
	defer c.completeWaiter(req.SessionID)

	inbound := &channel.InboundMessage{
		SessionID:   req.SessionID,
		Content:     req.Message,
		Attachments: req.Attachments,
	}
	select {
	case c.msgs <- inbound:
	case <-r.Context().Done():
		c.writeEvent(waiter, "error", "client disconnected")
		c.writeEvent(waiter, "done", "")
		return
	case <-c.internalClosed:
		c.writeEvent(waiter, "error", "server closed")
		c.writeEvent(waiter, "done", "")
		return
	}

	timeoutCtx, cancel := context.WithTimeout(r.Context(), c.requestTimeout)
	defer cancel()
	select {
	case <-waiter.done:
	case <-timeoutCtx.Done():
		c.writeEvent(waiter, "error", "request timed out")
		c.writeEvent(waiter, "done", "")
	}
}

func decodeChatRequest(r *stdhttp.Request) (*parsedChat, error) {
	ct := r.Header.Get(headerContentType)
	if strings.HasPrefix(ct, "multipart/form-data") {
		return decodeMultipartChat(r)
	}
	return decodeJSONChat(r)
}

func decodeJSONChat(r *stdhttp.Request) (*parsedChat, error) {
	decoder := json.NewDecoder(io.LimitReader(r.Body, maxJSONBodySize))
	decoder.DisallowUnknownFields()

	var raw struct {
		SessionID   string `json:"session_id"`
		Message     string `json:"message"`
		Attachments []struct {
			Filename string `json:"filename"`
			Data     string `json:"data"`
			MIME     string `json:"mime_type"`
		} `json:"attachments,omitempty"`
	}
	if err := decoder.Decode(&raw); err != nil {
		return nil, err
	}
	raw.SessionID = strings.TrimSpace(raw.SessionID)
	raw.Message = strings.TrimSpace(raw.Message)
	if raw.SessionID == "" {
		return nil, fmt.Errorf("session_id is required")
	}
	if raw.Message == "" && len(raw.Attachments) == 0 {
		return nil, fmt.Errorf("message or attachments is required")
	}
	out := &parsedChat{SessionID: raw.SessionID, Message: raw.Message}
	for _, a := range raw.Attachments {
		fn := strings.TrimSpace(a.Filename)
		if fn == "" {
			return nil, fmt.Errorf("attachment filename is required")
		}
		data, err := base64.StdEncoding.DecodeString(a.Data)
		if err != nil {
			return nil, fmt.Errorf("attachment %q: invalid base64: %w", fn, err)
		}
		att, err := attachmentFromBytes(fn, a.MIME, data)
		if err != nil {
			return nil, fmt.Errorf("attachment %q: %w", fn, err)
		}
		out.Attachments = append(out.Attachments, att)
	}
	return out, nil
}

func decodeMultipartChat(r *stdhttp.Request) (*parsedChat, error) {
	if err := r.ParseMultipartForm(maxMultipartMemory); err != nil {
		return nil, err
	}
	defer r.MultipartForm.RemoveAll()

	sid := strings.TrimSpace(r.FormValue("session_id"))
	msg := strings.TrimSpace(r.FormValue("message"))
	if sid == "" {
		return nil, fmt.Errorf("session_id is required")
	}
	fhs := r.MultipartForm.File["file"]
	if msg == "" && len(fhs) == 0 {
		return nil, fmt.Errorf("message or at least one file is required")
	}
	out := &parsedChat{SessionID: sid, Message: msg}
	for _, fh := range fhs {
		f, err := fh.Open()
		if err != nil {
			return nil, fmt.Errorf("file %q: %w", fh.Filename, err)
		}
		data, err := io.ReadAll(io.LimitReader(f, attachments.MaxDocumentBytes+1))
		f.Close()
		if err != nil {
			return nil, err
		}
		if len(data) > attachments.MaxDocumentBytes {
			return nil, fmt.Errorf("file %q: too large", fh.Filename)
		}
		fn := fh.Filename
		if fn == "" {
			fn = "upload"
		}
		mime := fh.Header.Get(headerContentType)
		att, err := attachmentFromBytes(fn, mime, data)
		if err != nil {
			return nil, fmt.Errorf("file %q: %w", fn, err)
		}
		out.Attachments = append(out.Attachments, att)
	}
	return out, nil
}

func attachmentFromBytes(filename, mime string, data []byte) (channel.Attachment, error) {
	if len(data) == 0 {
		return channel.Attachment{}, fmt.Errorf("empty file")
	}
	if im := attachments.ImageMIME(filename, mime, data); im != "" {
		return channel.Attachment{
			Filename: filepath.Base(filename),
			MIME:     im,
			Image:    data,
		}, nil
	}
	txt, err := attachments.ExtractText(filename, mime, data)
	if err != nil {
		return channel.Attachment{}, err
	}
	return channel.Attachment{
		Filename: filepath.Base(filename),
		MIME:     mime,
		Text:     txt,
	}, nil
}

func setSSEHeaders(w stdhttp.ResponseWriter) {
	h := w.Header()
	h.Set(headerContentType, contentTypeSSE)
	h.Set(headerCacheControl, "no-cache")
	h.Set(headerConnection, "keep-alive")
	h.Set(headerAccelBuffer, "no")
}

func writeSSEEvent(w io.Writer, event, data string) {
	if event != "" {
		_, _ = fmt.Fprintf(w, "event: %s\n", event)
	}
	if data == "" {
		_, _ = io.WriteString(w, "data:\n\n")
		return
	}
	for _, line := range strings.Split(data, "\n") {
		_, _ = fmt.Fprintf(w, "data: %s\n", line)
	}
	_, _ = io.WriteString(w, "\n")
}

func (c *Channel) writeEvent(waiter *responseWaiter, event, data string) {
	waiter.mu.Lock()
	defer waiter.mu.Unlock()
	writeSSEEvent(waiter.w, event, data)
	waiter.flusher.Flush()
}

func (c *Channel) registerWaiter(sessionID string, waiter *responseWaiter) bool {
	c.waitersMu.Lock()
	defer c.waitersMu.Unlock()
	if _, ok := c.waiters[sessionID]; ok {
		return false
	}
	c.waiters[sessionID] = waiter
	return true
}

func (c *Channel) getWaiter(sessionID string) *responseWaiter {
	c.waitersMu.RLock()
	defer c.waitersMu.RUnlock()
	return c.waiters[sessionID]
}

func (c *Channel) completeWaiter(sessionID string) {
	c.waitersMu.Lock()
	waiter := c.waiters[sessionID]
	delete(c.waiters, sessionID)
	c.waitersMu.Unlock()
	if waiter != nil {
		waiter.once.Do(func() { close(waiter.done) })
	}
}

func (c *Channel) lockSession(sessionID string) func() {
	c.sessionLocksMu.Lock()
	lock, ok := c.sessionLocks[sessionID]
	if !ok {
		lock = &sync.Mutex{}
		c.sessionLocks[sessionID] = lock
	}
	c.sessionLocksMu.Unlock()
	lock.Lock()
	return lock.Unlock
}
