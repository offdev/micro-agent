package memory

import (
	"fmt"
	"sync"
	"time"

	"offdev/micro-agent-go/internal/core"
)

// ConversationNode is a single node in a session history tree.
// It carries the conversation snapshot at that point, cumulative token counts,
// and the count of tool calls issued up to this node.
type ConversationNode struct {
	// ID uniquely identifies this node.
	ID string

	// ParentID is the ID of the parent node, or empty for root nodes.
	ParentID string

	// Conv is the conversation state at this node. Treat as read-only after
	// the node is inserted; mutate via the SessionStore's conversation pointer.
	Conv *core.Conversation

	// InputTokens and OutputTokens are cumulative totals for this branch.
	InputTokens  int
	OutputTokens int

	// ToolCalls is the total number of tool calls executed in this branch.
	ToolCalls int

	// CreatedAt is the wall-clock time when this node was created.
	CreatedAt time.Time
}

// ConversationTree is an append-only, concurrency-safe tree of ConversationNodes.
// It supports branching (Fork) to create child nodes from an existing node.
type ConversationTree struct {
	mu       sync.RWMutex
	nodes    map[string]*ConversationNode
	children map[string][]string // parentID → ordered child IDs
}

// NewConversationTree allocates an empty tree.
func NewConversationTree() *ConversationTree {
	return &ConversationTree{
		nodes:    make(map[string]*ConversationNode),
		children: make(map[string][]string),
	}
}

// Add inserts a node. If a node with the same ID already exists it is replaced.
func (t *ConversationTree) Add(node *ConversationNode) {
	t.mu.Lock()
	t.nodes[node.ID] = node
	if node.ParentID != "" {
		t.children[node.ParentID] = append(t.children[node.ParentID], node.ID)
	}
	t.mu.Unlock()
}

// Get returns the node with id, or (nil, false) when not found.
func (t *ConversationTree) Get(id string) (*ConversationNode, bool) {
	t.mu.RLock()
	node, ok := t.nodes[id]
	t.mu.RUnlock()
	return node, ok
}

// Fork creates a new child node branched from parentID with the given newID.
// The child's Conv is a shallow clone of the parent's Conv so the two branches
// share no message slice pointer.
// Returns an error when parentID is not found.
func (t *ConversationTree) Fork(parentID, newID string) (*ConversationNode, error) {
	t.mu.Lock()
	defer t.mu.Unlock()

	parent, ok := t.nodes[parentID]
	if !ok {
		return nil, fmt.Errorf("tree: parent node %q not found", parentID)
	}

	child := &ConversationNode{
		ID:           newID,
		ParentID:     parentID,
		Conv:         parent.Conv.Clone(),
		InputTokens:  parent.InputTokens,
		OutputTokens: parent.OutputTokens,
		ToolCalls:    parent.ToolCalls,
		CreatedAt:    time.Now(),
	}
	t.nodes[newID] = child
	t.children[parentID] = append(t.children[parentID], newID)
	return child, nil
}

// Children returns the IDs of all direct children of parentID, in insertion order.
func (t *ConversationTree) Children(parentID string) []string {
	t.mu.RLock()
	ch := t.children[parentID]
	out := make([]string, len(ch))
	copy(out, ch)
	t.mu.RUnlock()
	return out
}

// UpdateTokens adds delta input and output token counts to the node with id.
// No-op when id is not found.
func (t *ConversationTree) UpdateTokens(id string, inputDelta, outputDelta int) {
	t.mu.Lock()
	if node, ok := t.nodes[id]; ok {
		node.InputTokens += inputDelta
		node.OutputTokens += outputDelta
	}
	t.mu.Unlock()
}

// IncrToolCalls increments the tool-call counter for node id by delta.
func (t *ConversationTree) IncrToolCalls(id string, delta int) {
	t.mu.Lock()
	if node, ok := t.nodes[id]; ok {
		node.ToolCalls += delta
	}
	t.mu.Unlock()
}
