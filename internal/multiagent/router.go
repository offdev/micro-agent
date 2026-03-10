package multiagent

import (
	"context"
	"fmt"
	"strings"

	"offdev/micro-agent-go/internal/core"
)

// Router decides which sub-agent in a Pool should handle a given task.
// Implementations must be safe for concurrent use.
type Router interface {
	Route(ctx context.Context, task string, agents map[string]*core.Agent) (string, error)
}

// LLMRouter asks the LLM to pick the best agent for a task.
// It costs one extra LLM round-trip per routing decision; use KeywordRouter
// for zero-latency, deterministic routing when agent scopes are well-defined.
type LLMRouter struct {
	provider core.LLMProvider
	model    string
}

// NewLLMRouter returns an LLMRouter that uses provider and model for routing decisions.
func NewLLMRouter(provider core.LLMProvider, model string) *LLMRouter {
	return &LLMRouter{provider: provider, model: model}
}

// Route asks the LLM to choose an agent name from the pool for task.
func (r *LLMRouter) Route(ctx context.Context, task string, agents map[string]*core.Agent) (string, error) {
	if len(agents) == 0 {
		return "", fmt.Errorf("llm router: no agents registered")
	}

	var lines []string
	for name, a := range agents {
		if a.Instructions != "" {
			line := fmt.Sprintf("%s: %s", name, a.Instructions[:min(120, len(a.Instructions))])
			lines = append(lines, line)
		} else {
			lines = append(lines, name)
		}
	}

	prompt := fmt.Sprintf(
		"You are a task router. Choose the most appropriate agent for the task below.\n"+
			"Respond with ONLY the agent name — no explanation, no punctuation.\n\n"+
			"Available agents:\n%s\n\nTask: %s",
		strings.Join(lines, "\n"),
		task,
	)

	req := &core.CompletionRequest{
		Model:       r.model,
		Messages:    []core.Message{{Role: core.RoleUser, Content: prompt}},
		MaxTokens:   20,
		Temperature: 0,
	}
	resp, err := r.provider.Complete(ctx, req)
	if err != nil {
		return "", fmt.Errorf("llm router: %w", err)
	}

	chosen := strings.TrimSpace(resp.Content)
	if _, ok := agents[chosen]; ok {
		return chosen, nil
	}
	// Fuzzy fallback: accept the first pool name that appears anywhere in the response.
	for name := range agents {
		if strings.Contains(chosen, name) {
			return name, nil
		}
	}
	return "", fmt.Errorf("llm router: unrecognised agent %q (pool: %v)", chosen, poolNames(agents))
}

// KeywordRouter is a deterministic, zero-latency router.
// It iterates rules in registration order and returns the first agent whose
// keyword list contains a case-insensitive substring match with task.
//
// rules maps agent name → list of keywords.
type KeywordRouter struct {
	rules []kwRule
}

type kwRule struct {
	agent    string
	keywords []string
}

// NewKeywordRouter builds a KeywordRouter from a map of agent→keywords.
func NewKeywordRouter(rules map[string][]string) *KeywordRouter {
	r := &KeywordRouter{rules: make([]kwRule, 0, len(rules))}
	for agent, kws := range rules {
		r.rules = append(r.rules, kwRule{agent: agent, keywords: kws})
	}
	return r
}

// Route returns the first agent name whose keywords match task. Returns an
// error when no rule matches; callers should fall back to a default agent or
// chain with another Router.
func (r *KeywordRouter) Route(_ context.Context, task string, agents map[string]*core.Agent) (string, error) {
	lower := strings.ToLower(task)
	for _, rule := range r.rules {
		if _, ok := agents[rule.agent]; !ok {
			continue
		}
		for _, kw := range rule.keywords {
			if strings.Contains(lower, strings.ToLower(kw)) {
				return rule.agent, nil
			}
		}
	}
	return "", fmt.Errorf("keyword router: no rule matched task: %.80s", task)
}

func poolNames(agents map[string]*core.Agent) []string {
	names := make([]string, 0, len(agents))
	for name := range agents {
		names = append(names, name)
	}
	return names
}
