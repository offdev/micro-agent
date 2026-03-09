// Package memory provides in-memory session storage and SQLite-backed long-term memory.
package memory

import (
	"sync"

	"offdev/micro-agent-go/internal/core"
)

// SessionStore manages in-memory conversation sessions keyed by session ID.
// It is safe for concurrent use.
//
// Sessions grow unbounded unless maxMsgs > 0. When the message count exceeds
// maxMsgs, the oldest non-system messages are dropped to stay within the limit.
// Context compaction (summarization) is out of scope for v0.1; that is a v0.4 feature.
type SessionStore struct {
	mu       sync.RWMutex
	sessions map[string]*core.Conversation
	maxMsgs  int // 0 = unlimited
}

// NewSessionStore creates a SessionStore. maxMsgs ≤ 0 means unlimited.
func NewSessionStore(maxMsgs int) *SessionStore {
	return &SessionStore{
		sessions: make(map[string]*core.Conversation),
		maxMsgs:  maxMsgs,
	}
}

// Get returns the conversation for id and true, or nil and false if not found.
func (s *SessionStore) Get(id string) (*core.Conversation, bool) {
	s.mu.RLock()
	conv, ok := s.sessions[id]
	s.mu.RUnlock()
	return conv, ok
}

// GetOrCreate returns the existing conversation for id or creates a new empty one.
func (s *SessionStore) GetOrCreate(id string) *core.Conversation {
	s.mu.Lock()
	defer s.mu.Unlock()
	if conv, ok := s.sessions[id]; ok {
		return conv
	}
	conv := core.NewConversation(id)
	s.sessions[id] = conv
	return conv
}

// Put stores conv under id, applying the maxMsgs sliding-window if configured.
// The system message (if present as the first message) is always preserved.
func (s *SessionStore) Put(id string, conv *core.Conversation) {
	if s.maxMsgs > 0 && len(conv.Messages) > s.maxMsgs {
		msgs := conv.Messages
		start := len(msgs) - s.maxMsgs
		if msgs[0].Role == core.RoleSystem && start > 1 {
			// Preserve system message + the most recent (maxMsgs-1) messages.
			trimmed := make([]core.Message, 0, s.maxMsgs)
			trimmed = append(trimmed, msgs[0])
			trimmed = append(trimmed, msgs[start:]...)
			conv.Messages = trimmed
		} else {
			conv.Messages = msgs[start:]
		}
	}
	s.mu.Lock()
	s.sessions[id] = conv
	s.mu.Unlock()
}

// Delete removes the session for id. No-op when id is not present.
func (s *SessionStore) Delete(id string) {
	s.mu.Lock()
	delete(s.sessions, id)
	s.mu.Unlock()
}
