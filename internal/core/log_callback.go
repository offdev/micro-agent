package core

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
)

// LevelTrace is below slog.LevelDebug (-4), used for -vvv aggressive verbosity.
// Exported so cmd/ua can pass it to slog handler options.
const LevelTrace = slog.Level(-4)

// summaryCutoff is the maximum rune count before truncation at Debug level.
const summaryCutoff = 100

// LogCallback logs agent lifecycle events via a *slog.Logger.
// Verbosity controls the detail level:
//
//	1 (-v):   high-level actions at Info — loop start/end, llm calls, tool names
//	2 (-vv):  intermediate detail at Debug — token counts, truncated content and params
//	3 (-vvv): full detail at Trace — complete params, responses, and result content
//
// LogCallback is safe for concurrent use: all fields are read-only after construction.
type LogCallback struct {
	NoopCallback
	log       *slog.Logger
	verbosity int
}

// NewLogCallback creates a LogCallback with the given logger and verbosity level (1–3).
func NewLogCallback(log *slog.Logger, verbosity int) *LogCallback {
	return &LogCallback{log: log, verbosity: verbosity}
}

func (lc *LogCallback) BeforeAgentLoop(ctx context.Context, conv *Conversation) error {
	lc.log.InfoContext(ctx, "agent loop started",
		"conv", conv.ID,
		"message_count", len(conv.Messages),
	)
	return nil
}

func (lc *LogCallback) AfterAgentLoop(ctx context.Context, conv *Conversation) error {
	lc.log.InfoContext(ctx, "agent loop done",
		"conv", conv.ID,
		"message_count", len(conv.Messages),
	)
	return nil
}

func (lc *LogCallback) BeforeLLMCall(ctx context.Context, messages []Message) ([]Message, error) {
	if lc.verbosity >= 3 {
		lc.log.Log(ctx, LevelTrace, "llm call",
			"message_count", len(messages),
			"message_user", LastMessageContent(messages, RoleUser),
		)
	} else if lc.verbosity >= 2 {
		lastUserMessage := LastMessageContent(messages, RoleUser)
		lc.log.DebugContext(ctx, "llm call",
			"message_count", len(messages),
			"message_user", truncate(lastUserMessage, summaryCutoff),
		)
	} else {
		lc.log.InfoContext(ctx, "llm call", "message_count", len(messages))
	}
	return messages, nil
}

func (lc *LogCallback) AfterLLMCall(ctx context.Context, resp *Response) error {
	if lc.verbosity >= 3 {
		lc.log.Log(ctx, LevelTrace, "llm response",
			"in_tokens", resp.InputTokens,
			"out_tokens", resp.OutputTokens,
			"tool_calls", len(resp.ToolCalls),
			"content", resp.Content,
		)
	} else if lc.verbosity >= 2 {
		lc.log.DebugContext(ctx, "llm response",
			"in_tokens", resp.InputTokens,
			"out_tokens", resp.OutputTokens,
			"tool_calls", len(resp.ToolCalls),
			"content", truncate(resp.Content, summaryCutoff),
		)
	} else {
		lc.log.InfoContext(ctx, "llm response",
			"in_tokens", resp.InputTokens,
			"out_tokens", resp.OutputTokens,
			"tool_calls", len(resp.ToolCalls),
		)
	}
	return nil
}

func (lc *LogCallback) BeforeToolExecution(ctx context.Context, call ToolCall) (ToolCall, error) {
	if lc.verbosity >= 3 {
		lc.log.Log(ctx, LevelTrace, "tool call",
			"tool", call.Name,
			"params", string(call.Params),
		)
	} else if lc.verbosity >= 2 {
		lc.log.DebugContext(ctx, "tool call",
			"tool", call.Name,
			"details", toolSummary(call),
		)
	} else {
		lc.log.InfoContext(ctx, "tool call", "tool", call.Name)
	}
	return call, nil
}

func (lc *LogCallback) AfterToolExecution(ctx context.Context, call ToolCall, result ToolResult) error {
	if result.Err != nil {
		lc.log.WarnContext(ctx, "tool error", "tool", call.Name, "err", result.Err)
		return nil
	}
	if lc.verbosity >= 3 {
		lc.log.Log(ctx, LevelTrace, "tool done",
			"tool", call.Name,
			"content", result.Content,
		)
	} else if lc.verbosity >= 2 {
		lc.log.DebugContext(ctx, "tool done",
			"tool", call.Name,
			"content", truncate(result.Content, summaryCutoff),
		)
	} else {
		lc.log.InfoContext(ctx, "tool done", "tool", call.Name)
	}
	return nil
}

// toolSummary extracts a compact, human-readable summary of the key parameter(s)
// for known tools. Unknown tools fall back to the truncated raw JSON.
func toolSummary(call ToolCall) string {
	var p map[string]json.RawMessage
	if err := json.Unmarshal(call.Params, &p); err != nil {
		return truncate(string(call.Params), summaryCutoff)
	}
	str := func(key string) string {
		v, ok := p[key]
		if !ok {
			return ""
		}
		var s string
		if json.Unmarshal(v, &s) == nil {
			return s
		}
		return string(v)
	}
	kv := func(pairs ...string) string {
		var b strings.Builder
		for i := 0; i < len(pairs)-1; i += 2 {
			if pairs[i+1] == "" {
				continue
			}
			if b.Len() > 0 {
				b.WriteByte(' ')
			}
			fmt.Fprintf(&b, "%s=%s", pairs[i], pairs[i+1])
		}
		return b.String()
	}
	switch call.Name {
	case "read_file":
		return kv("action", "read", "path", str("path"))
	case "write_file":
		return kv("action", "write", "path", str("path"))
	case "append_file":
		return kv("action", "append", "path", str("path"))
	case "edit_file":
		return kv("action", "edit", "path", str("path"))
	case "list_dir":
		return kv("path", str("path"))
	case "shell_exec":
		return kv("cmd", truncate(str("command"), 80))
	case "run_tests":
		pattern := str("pattern")
		if pattern == "" {
			pattern = "./..."
		}
		return kv("dir", str("dir"), "pattern", pattern)
	case "memory_save":
		return kv("key", str("key"))
	case "memory_search":
		return kv("query", str("query"))
	case "memory_delete":
		return kv("key", str("key"))
	case "web_fetch":
		return kv("url", str("url"))
	case "browser_search":
		return kv("query", str("query"))
	case "browser_content":
		return kv("url", str("url"))
	case "browser_screenshot":
		return kv("url", str("url"), "full_page", str("full_page"))
	case "spawn_agent":
		return kv("agent", str("agent"), "task", truncate(str("task"), 80))
	default:
		return truncate(string(call.Params), summaryCutoff)
	}
}

// truncate shortens s to at most n bytes, appending "…" if truncated.
func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}

