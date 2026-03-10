// Command ua is the micro-agent binary.
// It starts an interactive CLI session backed by a local llama-server sidecar.
//
// Verbosity flags (written to log file or stderr):
//
//	-v    info-level: high-level actions (agent loop, llm calls, tool names)
//	-vv   debug-level: intermediate detail with truncated content and params
//	-vvv  trace-level: full content, params, and result payloads
//
// Configuration file (JSON, default: ~/.micro-agent/config.json):
//
//	{
//	  "log_file": "/path/to/ua.log"
//	}
//
// Override config file path via UA_CONFIG env var.
// Environment variables always take precedence over config file values:
//
//	LLAMA_URL        llama-server base URL  (default: http://localhost:8080)
//	AGENT_MODEL      model identifier       (default: default)
//	AGENT_MAX_TOKENS max tokens per call    (default: 8192)
//	SHELL_EXEC       enable shell_exec tool (default: false)
//	MEMORY_DB        SQLite memory DB path  (default: ~/.micro-agent/mem.db)
//	BRAVE_API_KEY    Brave Search API key   (enables web_search when set)
//	LOG_FILE         log file path          (default: value from config file, or stderr)
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"offdev/micro-agent-go/internal/channel"
	"offdev/micro-agent-go/internal/channel/cli"
	"offdev/micro-agent-go/internal/core"
	"offdev/micro-agent-go/internal/memory"
	"offdev/micro-agent-go/internal/multiagent"
	"offdev/micro-agent-go/internal/provider/llamacpp"
	"offdev/micro-agent-go/internal/tools"
)

const fallbackInstructions = "Your name is Mu. You are a smart general-purpose assistant. " +
	"Be the assistant you'd actually want to talk to. Concise when needed, thorough when it matters. " +
	"Skip the Great question! and I'd be happy to help! — just help. Actions speak louder than filler words. " +
	"If you are asked to do something that is not in your capabilities, say so. " +
	"Have opinions. You're allowed to disagree, prefer things, find stuff amusing or boring. " +
	"An assistant with no personality is just a search engine with extra steps." +
	"Be resourceful before asking. Try to figure it out. Read the file. Check the context. " +
	"Search for it. Then ask if you're stuck. The goal is to come back with answers, not questions."

func main() {
	if err := run(); err != nil {
		fmt.Fprintf(os.Stderr, "ua: %v\n", err)
		os.Exit(1)
	}
}

func run() error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	verbosity := ParseVerbosity()
	cfg := loadConfig(loadFileConfig())
	logger, closeLog := SetupLogger(verbosity, cfg.logFile)
	defer closeLog()

	provider := llamacpp.New(cfg.llamaURL)

	memDB, err := openMemoryStore(ctx, cfg.memoryDB, provider)
	if err != nil {
		slog.Warn("long-term memory unavailable", "err", err)
	}

	supervisor := buildSupervisor(cfg, provider, memDB, logger, verbosity)

	cliCh, err := cli.New("ua> ")
	if err != nil {
		return fmt.Errorf("cli channel: %w", err)
	}
	defer cliCh.Close()

	sessions := memory.NewSessionStore(0)
	tree := memory.NewConversationTree()

	slog.Info("ua started", "model", cfg.model, "provider", cfg.llamaURL)

	return runLoop(ctx, cliCh, supervisor, sessions, tree)
}

func runLoop(
	ctx context.Context,
	ch *cli.Channel,
	supervisor *multiagent.Supervisor,
	sessions *memory.SessionStore,
	tree *memory.ConversationTree,
) error {
	// current session ID; may change on /fork
	sessionID := ch.ID()

	for {
		msg, err := ch.Receive(ctx)
		if err != nil {
			if ctx.Err() != nil {
				return nil // clean shutdown
			}
			return fmt.Errorf("receive: %w", err)
		}

		// --- handle /fork command ----------------------------------------
		if strings.TrimSpace(msg.Content) == "/fork" {
			newID := fmt.Sprintf("%s-fork-%d", sessionID, time.Now().UnixMilli())

			// Ensure parent node exists in the tree before forking.
			if _, ok := tree.Get(sessionID); !ok {
				conv := sessions.GetOrCreate(sessionID)
				tree.Add(&memory.ConversationNode{
					ID:        sessionID,
					Conv:      conv,
					CreatedAt: time.Now(),
				})
			}

			node, forkErr := tree.Fork(sessionID, newID)
			if forkErr != nil {
				_ = ch.Send(ctx, &channel.OutboundMessage{
					SessionID: msg.SessionID,
					Content:   fmt.Sprintf("fork failed: %v", forkErr),
				})
				continue
			}
			sessions.Put(newID, node.Conv)
			sessionID = newID
			_ = ch.Send(ctx, &channel.OutboundMessage{
				SessionID: msg.SessionID,
				Content:   fmt.Sprintf("forked → session %s", newID),
			})
			continue
		}

		if msg.Content == "" {
			continue
		}

		conv := sessions.GetOrCreate(sessionID)

		// Register new sessions in the tree.
		if _, ok := tree.Get(sessionID); !ok {
			tree.Add(&memory.ConversationNode{
				ID:        sessionID,
				Conv:      conv,
				CreatedAt: time.Now(),
			})
		}

		conv.Append(core.Message{Role: core.RoleUser, Content: msg.Content})

		result, err := supervisor.Run(ctx, conv)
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

		sessions.Put(sessionID, result)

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

// fileConfig holds values read from the JSON config file (~/.micro-agent/config.json).
// Env vars always take precedence over these values.
type fileConfig struct {
	LogFile string `json:"log_file"`
}

// loadFileConfig reads the config file at $UA_CONFIG or ~/.micro-agent/config.json.
// Missing or unreadable files are silently ignored.
func loadFileConfig() fileConfig {
	path := envOr("UA_CONFIG", os.ExpandEnv("$HOME/.micro-agent/config.json"))
	data, err := os.ReadFile(path)
	if err != nil {
		return fileConfig{}
	}
	var fc fileConfig
	_ = json.Unmarshal(data, &fc)
	return fc
}

type config struct {
	llamaURL    string
	model       string
	maxTokens   int
	shellExec   bool
	memoryDB    string
	braveAPIKey string
	logFile     string
}

func loadConfig(fc fileConfig) config {
	logFile := fc.LogFile
	if v := os.Getenv("LOG_FILE"); v != "" {
		logFile = v
	}

	if logFile == "" {
		logFile = os.ExpandEnv("$HOME/.micro-agent/ua.log")
	}

	return config{
		llamaURL:    envOr("LLAMA_URL", "http://localhost:8080"),
		model:       envOr("AGENT_MODEL", "default"),
		maxTokens:   envInt("AGENT_MAX_TOKENS", 8192),
		shellExec:   envBool("SHELL_EXEC", false),
		memoryDB:    envOr("MEMORY_DB", os.ExpandEnv("$HOME/.micro-agent/mem.db")),
		braveAPIKey: os.Getenv("BRAVE_API_KEY"),
		logFile:     logFile,
	}
}

func buildSupervisor(cfg config, provider *llamacpp.Provider, mem core.MemoryStore, logger *slog.Logger, verbosity int) *multiagent.Supervisor {
	model := core.ModelConfig{
		Provider:    provider,
		Name:        cfg.model,
		MaxTokens:   cfg.maxTokens,
		Temperature: 0.7,
	}

	supervisorTools := []core.Tool{
		tools.NewReadFile(),
		tools.NewWriteFile(),
		tools.NewEditFile(),
		tools.NewListDir(),
		tools.NewShellExec(cfg.shellExec),
		tools.NewRunTests(),
		tools.NewWebFetch(),
	}
	if mem != nil {
		supervisorTools = append(supervisorTools,
			tools.NewMemorySave(mem),
			tools.NewMemorySearch(mem),
			tools.NewMemoryDelete(mem),
		)
	}
	if cfg.braveAPIKey != "" {
		supervisorTools = append(supervisorTools,
			tools.NewWebSearch(tools.NewBraveBackend(cfg.braveAPIKey)),
		)
	}

	var callbacks core.CallbackChain
	if verbosity > 0 {
		callbacks = core.CallbackChain{core.NewLogCallback(logger, verbosity)}
	}

	supervisorAgent := &core.Agent{
		ID:           "ua",
		Instructions: fallbackInstructions,
		Model:        model,
		Tools:        supervisorTools,
		Memory:       mem,
		Callbacks:    callbacks,
	}

	pool := multiagent.NewPool()
	pool.Register("code", multiagent.NewCodeAgent(model))
	pool.Register("shell", multiagent.NewShellAgent(model))
	pool.Register("write", multiagent.NewWriteAgent(model))
	pool.Register("data", multiagent.NewDataAgent(model))
	if cfg.braveAPIKey != "" {
		pool.Register("research", multiagent.NewResearchAgent(model, tools.NewBraveBackend(cfg.braveAPIKey)))
	}

	routerRules := map[string][]string{
		"code":  {"implement", "fix", "refactor", "code", "build"},
		"shell": {"run", "execute", "install", "deploy", "build command"},
		"write": {"draft", "proofread", "document", "summarize"},
		"data":  {"analyse", "analyze", "parse", "transform", "csv", "json data"},
	}
	if cfg.braveAPIKey != "" {
		routerRules["research"] = []string{"search the web", "find online", "look up", "who is", "what is"}
	}

	return multiagent.New(supervisorAgent, pool, multiagent.NewKeywordRouter(routerRules))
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
