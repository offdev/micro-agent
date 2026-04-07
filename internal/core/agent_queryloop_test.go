package core_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"offdev/micro-agent-go/internal/core"
)

type seqProvider struct {
	idx int
	seq []*core.Response
}

func (s *seqProvider) Complete(ctx context.Context, req *core.CompletionRequest) (*core.Response, error) {
	_ = ctx
	_ = req
	if s.idx >= len(s.seq) {
		return &core.Response{Content: "fallback"}, nil
	}
	r := s.seq[s.idx]
	s.idx++
	return r, nil
}

func (s *seqProvider) Stream(ctx context.Context, req *core.CompletionRequest) (<-chan core.Delta, error) {
	_ = ctx
	_ = req
	ch := make(chan core.Delta, 1)
	ch <- core.Delta{Done: true, Final: &core.Response{Content: "unused"}}
	close(ch)
	return ch, nil
}

func (s *seqProvider) Models(ctx context.Context) ([]core.ModelInfo, error) {
	_ = ctx
	return nil, nil
}

type echoTool struct{}

func (echoTool) Name() string { return "echo" }

func (echoTool) Description() string { return "echo" }

func (echoTool) Schema() json.RawMessage { return json.RawMessage(`{"type":"object"}`) }

func (echoTool) Execute(ctx context.Context, params json.RawMessage) (string, error) {
	_ = ctx
	_ = params
	return "ok", nil
}

func TestQueryLoop_phaseOrdering_toolCallThenText(t *testing.T) {
	t.Parallel()
	p := &seqProvider{seq: []*core.Response{
		{ToolCalls: []core.ToolCall{{ID: "c1", Name: "echo", Params: json.RawMessage(`{}`)}}},
		{Content: "done"},
	}}
	var streamStarts int
	var order []core.QueryEventKind
	a := &core.Agent{
		ID:    "t",
		Model: core.ModelConfig{Name: "m", Provider: p},
		Tools: []core.Tool{echoTool{}},
		QueryEventSink: func(e core.QueryEvent) {
			order = append(order, e.Kind)
			if e.Kind == core.QueryEventStreamRequestStart {
				streamStarts++
			}
		},
	}
	conv := core.NewConversation("s")
	conv.Messages = []core.Message{{Role: core.RoleUser, Content: "hi"}}
	_, err := a.Run(context.Background(), conv, nil)
	if err != nil {
		t.Fatal(err)
	}
	if streamStarts != 2 {
		t.Fatalf("expected 2 stream_request_start events, got %d", streamStarts)
	}
	if p.idx != 2 {
		t.Fatalf("expected 2 Complete calls, got %d", p.idx)
	}
	if len(conv.Messages) < 4 {
		t.Fatalf("expected user+assistant+tool+assistant, got %d messages", len(conv.Messages))
	}
	if order[0] != core.QueryEventStreamRequestStart {
		t.Fatalf("first event should be StreamRequestStart, got %v", order[0])
	}
}

func TestQueryLoop_maxTurnsTerminal(t *testing.T) {
	t.Parallel()
	p := &seqProvider{seq: []*core.Response{
		{ToolCalls: []core.ToolCall{{ID: "c1", Name: "echo", Params: json.RawMessage(`{}`)}}},
	}}
	var sawTerminal bool
	a := &core.Agent{
		ID:       "t",
		MaxTurns: 1,
		Model:    core.ModelConfig{Name: "m", Provider: p},
		Tools:    []core.Tool{echoTool{}},
		QueryEventSink: func(e core.QueryEvent) {
			if e.Kind == core.QueryEventTerminal && e.Terminal != nil &&
				e.Terminal.Reason == core.TerminalReasonMaxTurnsExceeded {
				sawTerminal = true
			}
		},
	}
	conv := core.NewConversation("s")
	conv.Messages = []core.Message{{Role: core.RoleUser, Content: "hi"}}
	_, err := a.Run(context.Background(), conv, nil)
	if !errors.Is(err, core.ErrMaxTurnsExceeded) {
		t.Fatalf("expected ErrMaxTurnsExceeded, got %v", err)
	}
	if !sawTerminal {
		t.Fatal("expected terminal event for max turns")
	}
	if p.idx != 1 {
		t.Fatalf("expected only 1 LLM call before cap, got %d", p.idx)
	}
}

func TestQueryLoop_streamRequestStartWithSink(t *testing.T) {
	t.Parallel()
	p := &seqProvider{seq: []*core.Response{{Content: "hi"}}}
	var starts []int
	a := &core.Agent{
		ID:    "t",
		Model: core.ModelConfig{Name: "m", Provider: p},
		QueryEventSink: func(e core.QueryEvent) {
			if e.Kind == core.QueryEventStreamRequestStart && e.StreamRequest != nil {
				starts = append(starts, e.StreamRequest.Turn)
			}
		},
	}
	conv := core.NewConversation("s")
	conv.Messages = []core.Message{{Role: core.RoleUser, Content: "x"}}
	_, err := a.Run(context.Background(), conv, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(starts) != 1 || starts[0] != 0 {
		t.Fatalf("expected [0] stream start turns, got %v", starts)
	}
}
