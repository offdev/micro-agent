package core

import "errors"

// QueryEventKind classifies agent query-loop events emitted for observability and UX
// (CLI, Telegram, tests). Kinds mirror Claude Code queryLoop yields where applicable.
type QueryEventKind int

const (
	// QueryEventStreamRequestStart is emitted immediately before each LLM request is built
	// (after prefetch stubs, aligned with Claude's stream_request_start).
	QueryEventStreamRequestStart QueryEventKind = iota
	// QueryEventPendingToolUseSummary carries a stub summary of the prior tool batch.
	QueryEventPendingToolUseSummary
	// QueryEventTombstone marks orphaned partial assistant rows after a failed stream
	// (stub trigger: future streaming retry / provider-specific paths; no default trigger).
	QueryEventTombstone
	// QueryEventTerminal signals a loop exit reason (max turns, completed, etc.).
	QueryEventTerminal
)

// QueryEvent is a single observable event from the query loop. Exactly one payload field
// should be set for a given Kind.
type QueryEvent struct {
	Kind QueryEventKind

	StreamRequest  *StreamRequestStart
	PendingSummary *PendingToolUseSummaryPayload
	Tombstone      *TombstonePayload
	Terminal       *QueryTerminal
}

// StreamRequestStart annotates QueryEventStreamRequestStart.
type StreamRequestStart struct {
	// Turn is the zero-based agentic iteration index (one LLM request per turn).
	Turn int
}

// PendingToolUseSummaryPayload is a stub for Claude's pendingToolUseSummary yield.
type PendingToolUseSummaryPayload struct {
	// Summary is reserved for a future structured summary string.
	Summary string
}

// TombstonePayload identifies assistant message rows to mark invalid after partial streams.
type TombstonePayload struct {
	// PartialAssistantIDs are opaque identifiers for conversation rows (stub).
	PartialAssistantIDs []string
}

// TerminalReason explains why the query loop stopped.
type TerminalReason int

const (
	// TerminalReasonCompleted indicates a normal finish (no further tool follow-up).
	TerminalReasonCompleted TerminalReason = iota
	// TerminalReasonMaxTurnsExceeded indicates MaxTurns was reached before the next LLM call.
	TerminalReasonMaxTurnsExceeded
)

// QueryTerminal annotates QueryEventTerminal.
type QueryTerminal struct {
	Reason TerminalReason
	// Err is set when the loop exits with an error (e.g. context cancel, LLM failure).
	Err error
}

// ErrMaxTurnsExceeded is returned from Agent.Run when MaxTurns > 0 and the loop would
// exceed the configured number of LLM turns.
var ErrMaxTurnsExceeded = errors.New("agent: max turns exceeded")
