package core

import "context"

// QueryState holds mutable loop state for future compaction and tool-use tracking.
type QueryState struct {
	Turn int

	// PendingToolSummary is a stub string carried across iterations (Claude pendingToolUseSummary).
	PendingToolSummary string
}

// QueryTracking carries chain identity and monotonic depth for sub-agent/tool chains
// (Claude toolUseContext chainId + depth). Stubs increment Depth each iteration.
type QueryTracking struct {
	ChainID string
	Depth   int
}

// DefaultQueryTracking returns a root chain when the caller does not supply tracking.
func DefaultQueryTracking() *QueryTracking {
	return &QueryTracking{ChainID: "root", Depth: 0}
}

// queryLoopParams configures one Agent.Run through the query loop.
type queryLoopParams struct {
	Agent *Agent

	Conv *Conversation

	StreamConsumer StreamConsumer

	MaxTurns int

	EventSink func(QueryEvent)

	Tracking *QueryTracking

	Hooks QueryLoopHooks

	DispatchTools func(ctx context.Context, calls []ToolCall) []ToolResult
}

func (p *queryLoopParams) emit(ev QueryEvent) {
	if p.EventSink != nil {
		p.EventSink(ev)
	}
}
