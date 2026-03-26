package core

import (
	"context"
	"fmt"
	"sync"
)

// StreamConsumer is called for each delta when Run uses streaming. When nil, Run uses
// Complete only. Thinking deltas are for display only; the consumer must not persist them.
type StreamConsumer func(d Delta)

// emptyResponseMaxRetries limits how many times the agent will retry an LLM turn
// that produced no content and no tool calls before failing the run.
const emptyResponseMaxRetries = 2

// emptyResponseRetryNudge is appended as a system message when retrying an empty
// LLM response to force the model to emit either content or a tool call.
const emptyResponseRetryNudge = `
Your previous turn was empty. The task is not complete.
You must do exactly one of the following:
1. produce the next tool call, or
2. provide a substantive assistant response, or
3. explicitly state that the task is complete.
Do not return an empty response.`

// Agent is the central unit of execution. It wraps a system prompt, a model configuration,
// a set of tools, optional long-term memory, and a callback chain.
//
// An Agent is safe for concurrent use: multiple goroutines may call Run simultaneously,
// each with its own Conversation. Internal state is read-only after construction.
type Agent struct {
	// ID is a unique identifier for this agent instance, used in memory entries and logs.
	ID string

	// Instructions is the system prompt prepended to every conversation on Run.
	// If the conversation already starts with a system message, Instructions is not prepended.
	Instructions string

	// Model holds the provider and generation parameters.
	Model ModelConfig

	// Tools is the set of tools available to this agent.
	// The agent builds an internal name→tool map at the start of each Run call.
	Tools []Tool

	// Memory is the optional long-term memory store. Nil disables long-term memory.
	Memory MemoryStore

	// Callbacks is the lifecycle hook chain. A nil slice is a valid no-op chain.
	Callbacks CallbackChain
}

// Run executes the agent loop for the given conversation.
//
// It prepends the system prompt (if Instructions is set and not already present), then iterates:
//  1. BeforeLLMCall callbacks
//  2. Provider completion (Stream when streamConsumer is non-nil, else Complete)
//  3. AfterLLMCall callbacks
//  4. If tool calls present: dispatch concurrently, fire per-tool callbacks, append results, continue
//  5. If no tool calls: stop
//
// When streamConsumer is non-nil, Run uses Provider.Stream and invokes it for each delta;
// only the final assistant message (from Delta.Final) is appended to the conversation.
// Run modifies conv in place and also returns it.
// ctx cancellation aborts the loop at the next blocking call.
func (a *Agent) Run(ctx context.Context, conv *Conversation, streamConsumer StreamConsumer) (*Conversation, error) {
	if a.Instructions != "" {
		if len(conv.Messages) == 0 || conv.Messages[0].Role != RoleSystem {
			conv.Messages = append([]Message{{Role: RoleSystem, Content: a.Instructions}}, conv.Messages...)
		}
	}

	// Build name→tool map once per Run to avoid per-iteration allocations.
	toolMap := make(map[string]Tool, len(a.Tools))
	for _, t := range a.Tools {
		toolMap[t.Name()] = t
	}

	if err := a.Callbacks.BeforeAgentLoop(ctx, conv); err != nil {
		return nil, err
	}

	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}

		baseMessages, err := a.Callbacks.BeforeLLMCall(ctx, conv.Messages)
		if err != nil {
			return nil, err
		}

		toolDefs := buildToolDefs(a.Tools)
		var resp *Response
		for attempt := 0; attempt <= emptyResponseMaxRetries; attempt++ {
			messages := baseMessages
			if attempt > 0 {
				messages = make([]Message, len(baseMessages)+1)
				copy(messages, baseMessages)
				messages[len(baseMessages)] = Message{
					Role:    RoleUser,
					Content: emptyResponseRetryNudge,
				}
			}

			req := &CompletionRequest{
				Model:             a.Model.Name,
				Messages:          messages,
				Tools:             toolDefs,
				MaxTokens:         a.Model.MaxTokens,
				Temperature:       a.Model.Temperature,
				TopP:              a.Model.TopP,
				TopK:              a.Model.TopK,
				MinP:              a.Model.MinP,
				PresencePenalty:   a.Model.PresencePenalty,
				RepetitionPenalty: a.Model.RepetitionPenalty,
				ThinkingEnabled:   a.Model.ThinkingEnabled,
			}

			if streamConsumer != nil {
				resp, err = a.runStreamingTurn(ctx, req, streamConsumer)
			} else {
				resp, err = a.Model.Provider.Complete(ctx, req)
			}
			if err != nil {
				return nil, fmt.Errorf("agent %s: llm: %w", a.ID, err)
			}

			if err := a.Callbacks.AfterLLMCall(ctx, resp); err != nil {
				return nil, err
			}

			// Reject empty responses before mutating the conversation; appending
			// an empty assistant message would poison subsequent turns in the same
			// session (Silent Failure Is Forbidden). Empty turns are retried with
			// an additional system nudge before failing the run.
			if resp.Content != "" || len(resp.ToolCalls) > 0 {
				break
			}
			if attempt == emptyResponseMaxRetries {
				return nil, fmt.Errorf("agent %s: empty response", a.ID)
			}
		}

		conv.Append(Message{
			Role:      RoleAssistant,
			Content:   resp.Content,
			ToolCalls: resp.ToolCalls,
		})

		if len(resp.ToolCalls) == 0 {
			break
		}

		results := a.dispatchTools(ctx, resp.ToolCalls, toolMap)

		for _, r := range results {
			content := r.Content
			if r.Err != nil {
				content = fmt.Sprintf("error: %s", r.Err)
			}
			conv.Append(Message{
				Role:       RoleTool,
				Content:    content,
				ToolCallID: r.CallID,
				Name:       r.Name,
			})
		}
	}

	if err := a.Callbacks.AfterAgentLoop(ctx, conv); err != nil {
		return nil, err
	}

	return conv, nil
}

// dispatchTools executes all tool calls concurrently and collects results in call order.
// Each call fires BeforeToolExecution (which may mutate or reject the call) then AfterToolExecution.
func (a *Agent) dispatchTools(ctx context.Context, calls []ToolCall, toolMap map[string]Tool) []ToolResult {
	results := make([]ToolResult, len(calls))
	var wg sync.WaitGroup

	for i, call := range calls {
		wg.Add(1)
		// Capture loop variables.
		go func(i int, call ToolCall) {
			defer wg.Done()

			call, err := a.Callbacks.BeforeToolExecution(ctx, call)
			if err != nil {
				results[i] = ToolResult{CallID: call.ID, Name: call.Name, Err: err}
				return
			}

			t, ok := toolMap[call.Name]
			if !ok {
				results[i] = ToolResult{
					CallID: call.ID,
					Name:   call.Name,
					Err:    fmt.Errorf("unknown tool: %s", call.Name),
				}
				return
			}

			content, execErr := t.Execute(ctx, call.Params)
			result := ToolResult{CallID: call.ID, Name: call.Name, Content: content, Err: execErr}

			// AfterToolExecution errors are not fatal to the loop.
			_ = a.Callbacks.AfterToolExecution(ctx, call, result)

			results[i] = result
		}(i, call)
	}

	wg.Wait()
	return results
}

// runStreamingTurn runs one LLM turn via Stream, invokes streamConsumer for each delta,
// and returns the final response (from Delta.Final or fallback to Complete).
func (a *Agent) runStreamingTurn(ctx context.Context, req *CompletionRequest, streamConsumer StreamConsumer) (*Response, error) {
	ch, err := a.Model.Provider.Stream(ctx, req)
	if err != nil {
		return nil, err
	}
	var final *Response
	for d := range ch {
		streamConsumer(d)
		if d.Done {
			final = d.Final
			break
		}
	}
	if final == nil {
		return a.Model.Provider.Complete(ctx, req)
	}
	return final, nil
}

func buildToolDefs(tools []Tool) []ToolDef {
	if len(tools) == 0 {
		return nil
	}
	defs := make([]ToolDef, len(tools))
	for i, t := range tools {
		defs[i] = ToolDef{
			Name:        t.Name(),
			Description: t.Description(),
			Parameters:  t.Schema(),
		}
	}
	return defs
}
