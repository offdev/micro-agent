package core

import "context"

// Callback defines lifecycle hooks called by the agent loop on every iteration.
// Implementations must be safe for concurrent use across multiple agent sessions.
//
// Returning a non-nil error from any hook aborts the current operation:
//   - BeforeAgentLoop / AfterAgentLoop: aborts the entire Run call.
//   - BeforeLLMCall: skips the LLM call and aborts the loop iteration.
//   - AfterLLMCall: aborts the loop iteration.
//   - BeforeToolExecution: aborts that specific tool call; the error is surfaced as the tool result.
//   - AfterToolExecution: errors are logged by the agent but do not abort the loop.
type Callback interface {
	BeforeAgentLoop(ctx context.Context, conv *Conversation) error
	AfterAgentLoop(ctx context.Context, conv *Conversation) error
	BeforeLLMCall(ctx context.Context, messages []Message) ([]Message, error)
	AfterLLMCall(ctx context.Context, response *Response) error
	BeforeToolExecution(ctx context.Context, call ToolCall) (ToolCall, error)
	AfterToolExecution(ctx context.Context, call ToolCall, result ToolResult) error
}

// CallbackChain executes a sequence of Callbacks in registration order.
// BeforeLLMCall threads messages through each callback in sequence; the
// output of one becomes the input of the next.
// A nil CallbackChain is valid and behaves as a no-op chain.
type CallbackChain []Callback

func (cc CallbackChain) BeforeAgentLoop(ctx context.Context, conv *Conversation) error {
	for _, cb := range cc {
		if err := cb.BeforeAgentLoop(ctx, conv); err != nil {
			return err
		}
	}
	return nil
}

func (cc CallbackChain) AfterAgentLoop(ctx context.Context, conv *Conversation) error {
	for _, cb := range cc {
		if err := cb.AfterAgentLoop(ctx, conv); err != nil {
			return err
		}
	}
	return nil
}

// BeforeLLMCall threads messages through each callback, allowing mutation or injection.
func (cc CallbackChain) BeforeLLMCall(ctx context.Context, messages []Message) ([]Message, error) {
	for _, cb := range cc {
		var err error
		messages, err = cb.BeforeLLMCall(ctx, messages)
		if err != nil {
			return nil, err
		}
	}
	return messages, nil
}

func (cc CallbackChain) AfterLLMCall(ctx context.Context, response *Response) error {
	for _, cb := range cc {
		if err := cb.AfterLLMCall(ctx, response); err != nil {
			return err
		}
	}
	return nil
}

// BeforeToolExecution threads the call through each callback, allowing parameter mutation or rejection.
func (cc CallbackChain) BeforeToolExecution(ctx context.Context, call ToolCall) (ToolCall, error) {
	for _, cb := range cc {
		var err error
		call, err = cb.BeforeToolExecution(ctx, call)
		if err != nil {
			return call, err
		}
	}
	return call, nil
}

// AfterToolExecution fires all callbacks; errors are returned but do not abort the agent loop.
func (cc CallbackChain) AfterToolExecution(ctx context.Context, call ToolCall, result ToolResult) error {
	for _, cb := range cc {
		if err := cb.AfterToolExecution(ctx, call, result); err != nil {
			return err
		}
	}
	return nil
}

// NoopCallback is a zero-allocation base implementation of Callback with all hooks as no-ops.
// Embed it to implement only the hooks relevant to your use case.
type NoopCallback struct{}

func (NoopCallback) BeforeAgentLoop(_ context.Context, _ *Conversation) error { return nil }
func (NoopCallback) AfterAgentLoop(_ context.Context, _ *Conversation) error  { return nil }
func (NoopCallback) BeforeLLMCall(_ context.Context, msgs []Message) ([]Message, error) {
	return msgs, nil
}
func (NoopCallback) AfterLLMCall(_ context.Context, _ *Response) error                      { return nil }
func (NoopCallback) BeforeToolExecution(_ context.Context, c ToolCall) (ToolCall, error)     { return c, nil }
func (NoopCallback) AfterToolExecution(_ context.Context, _ ToolCall, _ ToolResult) error   { return nil }
