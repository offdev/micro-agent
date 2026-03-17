package multiagent

import (
	"context"

	"offdev/micro-agent-go/internal/core"
)

// Supervisor embeds a core.Agent and augments it with sub-agent orchestration.
// When enabled, it injects the spawn_agent tool into the embedded agent's tool
// list so the LLM can delegate sub-tasks to specialised agents in the Pool.
//
// Recursive delegation is prevented by not registering spawn_agent on sub-agents.
// Supervisor.Run is identical to Agent.Run; the struct exists for type clarity and
// to ensure spawn_agent is always wired exactly once.
type Supervisor struct {
	*core.Agent
	Pool   *Pool
	Router Router
}

// New wires a Supervisor around agent. When noSpawn is false, the spawn_agent
// tool is appended to agent.Tools; agent must not already have a spawn_agent
// tool registered.
func New(agent *core.Agent, pool *Pool, router Router, noSpawn bool) *Supervisor {
	if !noSpawn {
		agent.Tools = append(agent.Tools, NewSpawnAgentTool(pool, router))
	}
	return &Supervisor{Agent: agent, Pool: pool, Router: router}
}

// Run delegates to the embedded Agent.Run. Pass a non-nil streamConsumer for CLI
// streaming (thinking + content); nil uses non-streaming completion.
func (s *Supervisor) Run(ctx context.Context, conv *core.Conversation, streamConsumer core.StreamConsumer) (*core.Conversation, error) {
	return s.Agent.Run(ctx, conv, streamConsumer)
}
