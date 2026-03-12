package multiagent

import (
	"context"
	"encoding/json"
	"fmt"

	"offdev/micro-agent-go/internal/core"
)

const spawnAgentSchema = `{
	"type": "object",
	"properties": {
		"agent": {
			"type": "string",
			"description": "Name of the sub-agent to delegate to. Omit to let the router decide."
		},
		"task": {
			"type": "string",
			"description": "Full description of the sub-task to hand off."
		}
	},
	"required": ["task"]
}`

type spawnAgentTool struct {
	pool   *Pool
	router Router
}

// NewSpawnAgentTool returns a tool that delegates tasks to named sub-agents in pool.
// Register this tool ONLY on the Supervisor to prevent recursive delegation.
//
// router may be nil if all callers are expected to always provide the agent name.
func NewSpawnAgentTool(pool *Pool, router Router) core.Tool {
	return &spawnAgentTool{pool: pool, router: router}
}

func (t *spawnAgentTool) Name() string { return "spawn_agent" }
func (t *spawnAgentTool) Description() string {
	return "Delegate a sub-task to a specialised sub-agent and return its final response."
}
func (t *spawnAgentTool) Schema() json.RawMessage { return json.RawMessage(spawnAgentSchema) }

// Execute runs the named sub-agent with task as the user prompt.
//
// Results are delivered via a Go channel so that context cancellation from the
// supervisor propagates into the sub-agent's Run call immediately.
func (t *spawnAgentTool) Execute(ctx context.Context, params json.RawMessage) (string, error) {
	var p struct {
		Agent string `json:"agent"`
		Task  string `json:"task"`
	}
	if err := json.Unmarshal(params, &p); err != nil {
		return "", fmt.Errorf("spawn_agent: parse params: %w", err)
	}
	if p.Task == "" {
		return "", fmt.Errorf("spawn_agent: task is required")
	}

	agentName := p.Agent
	if agentName == "" {
		if t.router == nil {
			return "", fmt.Errorf("spawn_agent: agent name required when no router is configured")
		}
		var err error
		agentName, err = t.router.Route(ctx, p.Task, t.pool.Snapshot())
		if err != nil {
			return "", fmt.Errorf("spawn_agent: route: %w", err)
		}
	}

	agent, ok := t.pool.Get(agentName)
	if !ok {
		return "", fmt.Errorf("spawn_agent: unknown agent %q; available: %v", agentName, t.pool.Names())
	}

	// Use a buffered channel so the goroutine never blocks even if ctx is
	// already cancelled before the select executes.
	type outcome struct {
		text string
		err  error
	}
	ch := make(chan outcome, 1)

	go func() {
		conv := core.NewConversation(fmt.Sprintf("spawn-%s", agentName))
		conv.Append(core.Message{Role: core.RoleUser, Content: p.Task})
		conv, err := agent.Run(ctx, conv, nil)
		if err != nil {
			ch <- outcome{err: fmt.Errorf("agent %s: %w", agentName, err)}
			return
		}
		for i := len(conv.Messages) - 1; i >= 0; i-- {
			if conv.Messages[i].Role == core.RoleAssistant && conv.Messages[i].Content != "" {
				ch <- outcome{text: conv.Messages[i].Content}
				return
			}
		}
		ch <- outcome{}
	}()

	select {
	case r := <-ch:
		return r.text, r.err
	case <-ctx.Done():
		return "", ctx.Err()
	}
}
