// Query loop (Claude queryLoop parity): prepare → model → recoveries → tools → prefetch
// consume → continue. Stubs are documented no-ops until filled in (see CODING.md).
// Out of scope: model fallback loop, mid-turn attachment queue, refreshTools between turns.
// Implemented in query_loop_*.go (same package as Agent) to avoid import cycles.
package core

import "context"

func runQueryLoop(ctx context.Context, p *queryLoopParams) error {
	if p.Agent == nil || p.Conv == nil || p.DispatchTools == nil {
		panic("runQueryLoop: Agent, Conv, and DispatchTools are required")
	}
	if p.Tracking == nil {
		p.Tracking = DefaultQueryTracking()
	}

	state := &QueryState{}
	memPref := startMemoryPrefetchStub(ctx, p)
	defer memPref.dispose()

	for {
		if err := ctx.Err(); err != nil {
			return err
		}

		if p.MaxTurns > 0 && state.Turn >= p.MaxTurns {
			p.emit(QueryEvent{
				Kind: QueryEventTerminal,
				Terminal: &QueryTerminal{
					Reason: TerminalReasonMaxTurnsExceeded,
					Err:    ErrMaxTurnsExceeded,
				},
			})
			return ErrMaxTurnsExceeded
		}

		done, err := runOneQueryIteration(ctx, p, memPref, state)
		if err != nil {
			return err
		}
		if done {
			return nil
		}
	}
}

func runOneQueryIteration(ctx context.Context, p *queryLoopParams, memPref memoryPrefetchHandle, state *QueryState) (done bool, err error) {
	skillPref := startSkillPrefetchStub(ctx, p)
	defer consumePrefetches(memPref, skillPref, p, p.Conv)

	p.emit(QueryEvent{
		Kind: QueryEventStreamRequestStart,
		StreamRequest: &StreamRequestStart{
			Turn: state.Turn,
		},
	})

	p.Tracking.Depth++

	if state.PendingToolSummary != "" {
		p.emit(QueryEvent{
			Kind:           QueryEventPendingToolUseSummary,
			PendingSummary: &PendingToolUseSummaryPayload{Summary: state.PendingToolSummary},
		})
	}

	msgs := p.Conv.Messages
	msgs, err = prepareAPIMessages(ctx, p, msgs)
	if err != nil {
		return false, err
	}

	msgs, err = p.Agent.Callbacks.BeforeLLMCall(ctx, msgs)
	if err != nil {
		return false, err
	}

	if err := p.Hooks.beforeModel(ctx); err != nil {
		return false, err
	}

	if synthetic, block := checkPreAPITokenBlock(ctx, p, msgs); block {
		_ = synthetic
	}

	resp, err := runModelTurn(ctx, p, msgs)
	if err != nil {
		return false, err
	}
	if err := p.Hooks.postSampling(ctx, resp); err != nil {
		return false, err
	}

	p.Conv.Append(Message{
		Role:      RoleAssistant,
		Content:   resp.Content,
		ToolCalls: resp.ToolCalls,
	})
	state.Turn++

	if len(resp.ToolCalls) == 0 {
		if rec, err := reactiveRecoverNoTools(ctx, p, resp); err != nil {
			return false, err
		} else if rec {
		}
		if err := escalateMaxOutputTokens(ctx, p, resp); err != nil {
			return false, err
		}
		if err := p.Hooks.stopHooks(ctx); err != nil {
			return false, err
		}
		cont, err := p.Hooks.tokenBudget(ctx)
		if err != nil {
			return false, err
		}
		if cont {
			return false, nil
		}
		p.emit(QueryEvent{
			Kind: QueryEventTerminal,
			Terminal: &QueryTerminal{
				Reason: TerminalReasonCompleted,
			},
		})
		return true, nil
	}

	results := p.DispatchTools(ctx, resp.ToolCalls)
	for _, r := range results {
		content := r.Content
		if r.Err != nil {
			content = "error: " + r.Err.Error()
		}
		p.Conv.Append(Message{
			Role:       RoleTool,
			Content:    content,
			ToolCallID: r.CallID,
			Name:       r.Name,
		})
	}

	state.PendingToolSummary = ""

	return false, nil
}
