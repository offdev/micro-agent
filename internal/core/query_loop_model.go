package core

import (
	"context"
	"fmt"
)

const queryLoopEmptyResponseMaxRetries = 2

const queryLoopEmptyResponseRetryNudge = `
Your previous turn was empty. The task is not complete.
You must do exactly one of the following:
1. produce the next tool call, or
2. provide a substantive assistant response, or
3. explicitly state that the task is complete.
Do not return an empty response.`

func runModelTurn(ctx context.Context, p *queryLoopParams, baseMessages []Message) (*Response, error) {
	var resp *Response
	for attempt := 0; attempt <= queryLoopEmptyResponseMaxRetries; attempt++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}

		messages := baseMessages
		if attempt > 0 {
			messages = make([]Message, len(baseMessages)+1)
			copy(messages, baseMessages)
			messages[len(baseMessages)] = Message{
				Role:    RoleUser,
				Content: queryLoopEmptyResponseRetryNudge,
			}
		}

		req := buildCompletionRequest(p.Agent, messages)

		var err error
		if p.StreamConsumer != nil {
			resp, err = runStreamingTurn(ctx, p.Agent, req, p.StreamConsumer)
		} else {
			resp, err = p.Agent.Model.Provider.Complete(ctx, req)
		}
		if err != nil {
			if withholdRecoverableError(err) {
			}
			return nil, fmt.Errorf("agent %s: llm: %w", p.Agent.ID, err)
		}

		if err := p.Agent.Callbacks.AfterLLMCall(ctx, resp); err != nil {
			return nil, err
		}

		if resp.Content != "" || len(resp.ToolCalls) > 0 {
			break
		}
		if attempt == queryLoopEmptyResponseMaxRetries {
			return nil, fmt.Errorf("agent %s: empty response", p.Agent.ID)
		}
	}
	return resp, nil
}

func buildCompletionRequest(a *Agent, messages []Message) *CompletionRequest {
	return &CompletionRequest{
		Model:             a.Model.Name,
		Messages:          messages,
		Tools:             buildToolDefsForRequest(a.Tools),
		MaxTokens:         a.Model.MaxTokens,
		Temperature:       a.Model.Temperature,
		TopP:              a.Model.TopP,
		TopK:              a.Model.TopK,
		MinP:              a.Model.MinP,
		PresencePenalty:   a.Model.PresencePenalty,
		RepetitionPenalty: a.Model.RepetitionPenalty,
		ThinkingEnabled:   a.Model.ThinkingEnabled,
	}
}

func buildToolDefsForRequest(tools []Tool) []ToolDef {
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

func runStreamingTurn(ctx context.Context, a *Agent, req *CompletionRequest, streamConsumer StreamConsumer) (*Response, error) {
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

// ApplyQueryLoopTombstones is a stub for invalidating partial assistant rows after streaming failure.
func ApplyQueryLoopTombstones(_ *Conversation, _ []string) {}
