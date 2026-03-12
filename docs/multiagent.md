# Multi-Agent System

**Package:** `internal/multiagent`  
**Related Milestone:** milestone-2  
**Last Updated:** 2026-03-10 (logging added)

---

## Overview

The `multiagent` package extends the single-agent foundation into a multi-agent pipeline. A `Supervisor` agent orchestrates a `Pool` of specialised sub-agents via the `spawn_agent` tool. Sub-agents communicate with the supervisor through Go channels; all execution is in-process.

---

## Components

### Supervisor

```go
type Supervisor struct {
    *core.Agent
    Pool   *Pool
    Router Router
}

func New(agent *core.Agent, pool *Pool, router Router) *Supervisor
```

`Supervisor` embeds `*core.Agent` so it participates in the full callback and memory pipeline. `New` appends the `spawn_agent` tool to `agent.Tools`; do not register `spawn_agent` manually.

`Supervisor.Run` delegates to `Agent.Run`. When the LLM invokes `spawn_agent`, the tool dispatches a sub-task to the pool asynchronously and returns the result.

**Recursive delegation is prevented by design:** `spawn_agent` is registered only on the Supervisor, not on sub-agents.

---

### Pool

```go
type Pool struct { ... }

func NewPool() *Pool
func (p *Pool) Register(name string, agent *core.Agent)
func (p *Pool) Get(name string) (*core.Agent, bool)
func (p *Pool) Snapshot() map[string]*core.Agent
func (p *Pool) Names() []string
```

Thread-safe, append-friendly registry of named sub-agents. Registrations are expected at startup; `Snapshot` returns an independent copy of the agent map for safe concurrent reads.

---

### Router Interface

```go
type Router interface {
    Route(ctx context.Context, task string, agents map[string]*core.Agent) (string, error)
}
```

Two built-in implementations:

| Implementation   | Latency        | Deterministic | Use case                          |
|------------------|---------------|---------------|-----------------------------------|
| `KeywordRouter`  | Zero (no LLM) | Yes           | Well-scoped deployments           |
| `LLMRouter`      | +1 LLM call   | No            | General/ambiguous task routing    |

#### KeywordRouter

```go
router := multiagent.NewKeywordRouter(map[string][]string{
    "code":     {"implement", "fix", "refactor", "code", "build"},
    "research": {"find", "search", "look up", "what is"},
    "shell":    {"run", "execute", "install", "deploy"},
})
```

Iterates rules in registration order; returns the first agent whose keyword list contains a case-insensitive substring match with the task.

#### LLMRouter

```go
router := multiagent.NewLLMRouter(provider, modelName)
```

Sends a single low-temperature completion to pick the best agent. Falls back to fuzzy name matching if the model returns extra text. Costs one LLM round-trip per routing decision.

---

### spawn_agent Tool

Registered automatically by `New`. Parameters:

| Field   | Type   | Required | Description                                              |
|---------|--------|----------|----------------------------------------------------------|
| `task`  | string | yes      | Full description of the sub-task                         |
| `agent` | string | no       | Target agent name; omit to let the Router decide         |

Sub-agent results are delivered via a Go channel:
- Context cancellation from the supervisor propagates into the sub-agent's `Run` call
- The sub-agent runs its own full agent loop (may call tools, multiple LLM turns)
- The final assistant message is returned as the tool result

---

### Sub-Agent Constructors

```go
func NewCodeAgent(model core.ModelConfig) *core.Agent
func NewShellAgent(model core.ModelConfig) *core.Agent
func NewResearchAgent(model core.ModelConfig, searchBackend tools.SearchBackend, browserlessURL string) *core.Agent
func NewWriteAgent(model core.ModelConfig) *core.Agent
func NewDataAgent(model core.ModelConfig) *core.Agent
```

Each returns a `*core.Agent` with a domain-specific system prompt and a minimal tool set:

| Agent     | Tools                                                                           |
|-----------|---------------------------------------------------------------------------------|
| `code`    | read_file, write_file, edit_file, list_dir, run_tests                          |
| `shell`   | shell_exec (enabled), read_file, list_dir                                      |
| `research`| browser_search, web_fetch, browser_content, browser_screenshot                 |
| `write`   | read_file, write_file, edit_file                                               |
| `data`    | read_file, write_file, shell_exec (enabled)                                    |

---

## Wiring Example

```go
pool := multiagent.NewPool()
pool.Register("code", multiagent.NewCodeAgent(model))
pool.Register("shell", multiagent.NewShellAgent(model))
pool.Register("research", multiagent.NewResearchAgent(model, tools.NewBraveBackend(apiKey)))

router := multiagent.NewKeywordRouter(map[string][]string{
    "code":     {"code", "implement", "bug", "test"},
    "shell":    {"run", "execute", "install"},
    "research": {"find", "search", "look up"},
})

supervisorAgent := &core.Agent{
    ID:           "supervisor",
    Instructions: "You are a general-purpose assistant...",
    Model:        model,
    Tools:        []core.Tool{/* other supervisor tools */},
}
supervisor := multiagent.New(supervisorAgent, pool, router)
conv, err := supervisor.Run(ctx, core.NewConversation("session-1"), nil)
```

---

## Session History Tree

`internal/memory.ConversationTree` tracks conversation branches. When a user sends `/fork`, the CLI loop:
1. Clones the current conversation into a new session ID
2. Registers both as nodes in the tree (parent → child)
3. Switches to the new branch

The tree preserves cumulative token counts and tool call counts per branch.

```go
tree := memory.NewConversationTree()
child, err := tree.Fork(parentID, newID)     // clone + register
tree.UpdateTokens(nodeID, inputDelta, outDelta)
tree.IncrToolCalls(nodeID, n)
```

---

## Cloud Providers

Cloud providers are **separate Go modules** under `provider/` to keep the core module dependency-free of cloud SDK dependencies:

| Module path                               | Provider        | API endpoint base URL                                       |
|-------------------------------------------|-----------------|-------------------------------------------------------------|
| `offdev/micro-agent-go/provider/anthropic`| Anthropic        | `https://api.anthropic.com`                                 |
| `offdev/micro-agent-go/provider/openai`   | OpenAI           | `https://api.openai.com`                                    |
| `offdev/micro-agent-go/provider/groq`     | Groq             | `https://api.groq.com`                                      |
| `offdev/micro-agent-go/provider/google`   | Google Gemini    | `https://generativelanguage.googleapis.com`                 |

Each implements `core.LLMProvider` (`Complete`, `Stream`, `Models`) using `net/http` directly — no external SDK dependencies.

Build a provider individually:

```sh
cd provider/anthropic && go build ./...
```

Due to the non-standard module path (`offdev/micro-agent-go` lacks a dot in the first element), each provider's `go.mod` uses a `replace` directive to resolve the main module locally:

```
replace offdev/micro-agent-go v0.0.0 => ../..
```

---

## Logging and Verbosity

Structured logging uses `log/slog` (standard library). Log output is written to the configured log file, or to stderr if no file is set.

### Verbosity Flags

Pass one of the following flags to `ua` at startup:

| Flag   | slog Level | Behaviour                                                                 |
|--------|-----------|---------------------------------------------------------------------------|
| (none) | Warn      | Existing behaviour: warnings and errors only                              |
| `-v`   | Info      | High-level actions: loop start/end, LLM calls, tool names, token counts  |
| `-vv`  | Debug     | Intermediate detail: truncated content, params, and result summaries      |
| `-vvv` | Trace     | Full detail: complete params JSON, full LLM responses, full tool results  |

At `-vvv` the handler also records source file and line number.

### Config File

Configuration is loaded by `internal/config.Load()` from a **nested JSON** file and environment (env overrides file). Default file: `~/.micro-agent/config.json`. Override with `UA_CONFIG`. See `docs/config.md` for the full schema and `examples/config.json` for an example. `LOG_FILE` (or `default.log_file` in the file) controls the log path; if unset, output goes to stderr.

### LogCallback (`internal/core/log_callback.go`)

`LogCallback` implements `core.Callback` and is wired into the agent at startup when any verbosity flag is set. It logs:

| Hook                  | `-v`                             | `-vv`                                     | `-vvv`                        |
|-----------------------|----------------------------------|-------------------------------------------|-------------------------------|
| `BeforeAgentLoop`     | conv ID, message count           | +                                         | +                             |
| `AfterAgentLoop`      | conv ID, final message count     | +                                         | +                             |
| `BeforeLLMCall`       | message count                    | + last user message (truncated, 200 chars)| + full                        |
| `AfterLLMCall`        | token counts, tool call count    | + response summary (truncated)            | + full content                |
| `BeforeToolExecution` | tool name                        | + params (truncated)                      | + full params JSON            |
| `AfterToolExecution`  | tool name                        | + result content (truncated)              | + full result content         |

`AfterToolExecution` always logs at `Warn` on error, regardless of verbosity level.

`LevelTrace` (`slog.Level(-8)`) is exported from the package for use in slog handler configuration.

---

## New Tools (v0.2)

### Memory Tools (`internal/tools/memory.go`)

| Tool name       | Description                                  | Required params        |
|-----------------|----------------------------------------------|------------------------|
| `memory_save`   | Save/upsert a key-content entry              | `key`, `content`       |
| `memory_search` | Full-text or vector search                   | `query`                |
| `memory_delete` | Delete entry by key                          | `key`                  |

Wire with `tools.NewMemorySave(store)` etc., where `store` is a `core.MemoryStore`.

### Web Tools (`internal/tools/search.go`, `web_fetch.go`)

| Tool name       | Description                                       | Required params  |
|-----------------|---------------------------------------------------|------------------|
| `browser_search`| Web search via DuckDuckGo HTML results (no API)   | `query`          |
| `web_fetch`     | Fetch URL, extract plain text                     | `url`            |

`browser_search` scrapes DuckDuckGo's normal HTML search results (not an API)
and returns the top N results as `[index] title\nurl\nsnippet` lines.
`web_fetch` strips HTML tags and truncates output at 10 000 characters.

### run_tests (`internal/tools/run_tests.go`)

Runs `go test -v [flags] [pattern]` in a configurable directory. Returns combined stdout+stderr with a PASS/FAIL summary prefix.

```json
{ "dir": "./", "pattern": "./...", "flags": ["-race"] }
```
