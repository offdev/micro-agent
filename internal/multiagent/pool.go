// Package multiagent provides the Supervisor, Pool, Router, and sub-agent
// constructors for building multi-agent pipelines on top of core.Agent.
package multiagent

import (
	"sort"
	"sync"

	"offdev/micro-agent-go/internal/core"
)

// Pool manages a named set of sub-agents. Registrations are expected at startup;
// concurrent reads during execution are the common case. Safe for concurrent use.
type Pool struct {
	mu     sync.RWMutex
	agents map[string]*core.Agent
}

// NewPool allocates an empty Pool.
func NewPool() *Pool {
	return &Pool{agents: make(map[string]*core.Agent)}
}

// Register adds or replaces the named agent. Calling Register concurrently
// with Get or Snapshot is safe.
func (p *Pool) Register(name string, agent *core.Agent) {
	p.mu.Lock()
	p.agents[name] = agent
	p.mu.Unlock()
}

// Get returns the named agent and true, or nil and false when not found.
func (p *Pool) Get(name string) (*core.Agent, bool) {
	p.mu.RLock()
	a, ok := p.agents[name]
	p.mu.RUnlock()
	return a, ok
}

// Snapshot returns an independent copy of the name→agent map. Callers may
// iterate the returned map without holding the pool lock.
func (p *Pool) Snapshot() map[string]*core.Agent {
	p.mu.RLock()
	out := make(map[string]*core.Agent, len(p.agents))
	for k, v := range p.agents {
		out[k] = v
	}
	p.mu.RUnlock()
	return out
}

// Names returns a sorted list of all registered agent names.
func (p *Pool) Names() []string {
	p.mu.RLock()
	names := make([]string, 0, len(p.agents))
	for name := range p.agents {
		names = append(names, name)
	}
	p.mu.RUnlock()
	sort.Strings(names)
	return names
}
