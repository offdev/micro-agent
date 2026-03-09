// Command ua is the micro-agent binary.
// It starts an interactive CLI session backed by a local llama-server sidecar.
//
// Configuration is via environment variables:
//
//	LLAMA_URL        llama-server base URL  (default: http://localhost:8080)
//	AGENT_MODEL      model identifier       (default: default)
//	AGENT_MAX_TOKENS max tokens per call    (default: 8192)
//	SHELL_EXEC       enable shell_exec tool (default: false)
//	MEMORY_DB        SQLite memory DB path  (default: ~/.micro-agent/mem.db)
package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"strconv"
	"syscall"

	"offdev/micro-agent-go/internal/channel"
	"offdev/micro-agent-go/internal/channel/cli"
	"offdev/micro-agent-go/internal/core"
	"offdev/micro-agent-go/internal/memory"
	"offdev/micro-agent-go/internal/provider/llamacpp"
	"offdev/micro-agent-go/internal/tools"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintf(os.Stderr, "ua: %v\n", err)
		os.Exit(1)
	}
}

func run() error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	cfg := loadConfig()

	provider := llamacpp.New(cfg.llamaURL)

	memDB, err := openMemoryStore(ctx, cfg.memoryDB, provider)
	if err != nil {
		slog.Warn("long-term memory unavailable", "err", err)
	}

	agent := buildAgent(cfg, provider, memDB)

	cliCh, err := cli.New("ua> ")
	if err != nil {
		return fmt.Errorf("cli channel: %w", err)
	}
	defer cliCh.Close()

	sessions := memory.NewSessionStore(0)

	slog.Info("ua started", "model", cfg.model, "provider", cfg.llamaURL)

	return runLoop(ctx, cliCh, agent, sessions)
}

func runLoop(
	ctx context.Context,
	ch *cli.Channel,
	agent *core.Agent,
	sessions *memory.SessionStore,
) error {
	for {
		msg, err := ch.Receive(ctx)
		if err != nil {
			if ctx.Err() != nil {
				return nil // clean shutdown
			}
			return fmt.Errorf("receive: %w", err)
		}

		conv := sessions.GetOrCreate(msg.SessionID)
		conv.Append(core.Message{Role: core.RoleUser, Content: msg.Content})

		result, err := agent.Run(ctx, conv)
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			_ = ch.Send(ctx, &channel.OutboundMessage{
				SessionID: msg.SessionID,
				Content:   fmt.Sprintf("error: %v", err),
			})
			continue
		}

		sessions.Put(msg.SessionID, result)

		// Deliver the last assistant message.
		for i := len(result.Messages) - 1; i >= 0; i-- {
			if result.Messages[i].Role == core.RoleAssistant {
				_ = ch.Send(ctx, &channel.OutboundMessage{
					SessionID: msg.SessionID,
					Content:   result.Messages[i].Content,
				})
				break
			}
		}
	}
}

// ---- wiring helpers ----------------------------------------------------------

type config struct {
	llamaURL  string
	model     string
	maxTokens int
	shellExec bool
	memoryDB  string
}

func loadConfig() config {
	cfg := config{
		llamaURL:  envOr("LLAMA_URL", "http://localhost:8080"),
		model:     envOr("AGENT_MODEL", "default"),
		maxTokens: envInt("AGENT_MAX_TOKENS", 8192),
		shellExec: envBool("SHELL_EXEC", false),
		memoryDB:  envOr("MEMORY_DB", os.ExpandEnv("$HOME/.micro-agent/mem.db")),
	}
	return cfg
}

func buildAgent(cfg config, provider *llamacpp.Provider, mem core.MemoryStore) *core.Agent {
	agentTools := []core.Tool{
		tools.NewReadFile(),
		tools.NewWriteFile(),
		tools.NewEditFile(),
		tools.NewListDir(),
		tools.NewShellExec(cfg.shellExec),
	}

	return &core.Agent{
		ID:           "ua",
		Instructions: "You are a helpful general-purpose assistant.",
		Model: core.ModelConfig{
			Provider:    provider,
			Name:        cfg.model,
			MaxTokens:   cfg.maxTokens,
			Temperature: 0.7,
		},
		Tools:  agentTools,
		Memory: mem,
	}
}

func openMemoryStore(ctx context.Context, path string, provider *llamacpp.Provider) (core.MemoryStore, error) {
	dir := os.ExpandEnv("$HOME/.micro-agent")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("mkdir %s: %w", dir, err)
	}
	store, err := memory.NewSQLiteStore(path, provider.Embed)
	if err != nil {
		return nil, err
	}
	return store, nil
}

// ---- env helpers -------------------------------------------------------------

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func envInt(key string, fallback int) int {
	if v := os.Getenv(key); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			return n
		}
	}
	return fallback
}

func envBool(key string, fallback bool) bool {
	if v := os.Getenv(key); v != "" {
		b, err := strconv.ParseBool(v)
		if err == nil {
			return b
		}
	}
	return fallback
}
