// Command ua is the micro-agent binary.
// It starts an interactive CLI session backed by a local llama-server sidecar.
//
// Mode flags:
//
//	--interactive  force interactive mode (CLI channel); default when stdin is a TTY
//	--daemon       force daemon mode (no CLI, log to STDERR + log file); default when stdin is not a TTY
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
//	  "llama_url":             "http://localhost:8080",
//	  "agent_model":           "default",
//	  "agent_max_tokens":      8192,
//	  "shell_exec":            false,
//	  "workdir":               "$HOME/.micro-agent/workdir",
//	  "memory_db":             "$HOME/.micro-agent/mem.db",
//	  "brave_api_key":         "",
//	  "log_file":              "$HOME/.micro-agent/ua.log",
//	  "telegram_bot_token":    "",
//	  "telegram_chat_id":      0,
//	  "cron_enabled":          false,
//	  "heartbeat_file":        "HEARTBEAT.md",
//	  "cron_interval":         "1m"
//	}
//
// Override config file path via UA_CONFIG env var.
// Environment variables always take precedence over config file values:
//
//	WORKDIR                working directory for agent process (default: ~/.micro-agent/workdir)
//	LLAMA_URL              llama-server base URL              (default: http://localhost:8080)
//	AGENT_MODEL            model identifier                   (default: default)
//	AGENT_MAX_TOKENS       max tokens per call                (default: 8192)
//	SHELL_EXEC             enable shell_exec tool             (default: false)
//	MEMORY_DB              SQLite memory DB path              (default: ~/.micro-agent/mem.db)
//	BRAVE_API_KEY          Brave Search API key               (enables web_search when set)
//	LOG_FILE               log file path                      (default: value from config file, or ~/.micro-agent/ua.log)
//	TELEGRAM_BOT_TOKEN     Telegram bot token                 (enables Telegram channel when set)
//	TELEGRAM_CHAT_ID       default Telegram chat ID           (makes chat_id optional in telegram_send)
//	CRON_ENABLED           enable cron/heartbeat channel      (default: false)
//	HEARTBEAT_FILE         heartbeat content file path        (default: HEARTBEAT.md in cwd)
//	CRON_INTERVAL          cron tick interval (e.g. "1m")     (default: 1m)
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
	"sync"
	"syscall"
	"time"

	"offdev/micro-agent-go/internal/channel"
	"offdev/micro-agent-go/internal/channel/cli"
	"offdev/micro-agent-go/internal/channel/cron"
	"offdev/micro-agent-go/internal/channel/telegram"
	"offdev/micro-agent-go/internal/core"
	"offdev/micro-agent-go/internal/logger"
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

// workerPoolSize limits the number of concurrent agent invocations.
const workerPoolSize = 8

func main() {
	if err := run(); err != nil {
		fmt.Fprintf(os.Stderr, "ua: %v\n", err)
		os.Exit(1)
	}
}

func run() error {
	sigCtx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	ctx, cancel := context.WithCancel(sigCtx)
	defer cancel()

	verbosity := logger.ParseVerbosity()
	interactive, daemon := parseMode()
	cfg := loadConfig(loadFileConfig())
	log, closeLog := logger.Setup(verbosity, cfg.logFile, daemon)
	defer closeLog()

	provider := llamacpp.New(cfg.llamaURL)
	if verbosity >= 3 {
		provider.SetTraceLogger(log)
	}
	memDB, err := openMemoryStore(ctx, cfg.memoryDB, provider)
	if err != nil {
		slog.Warn("long-term memory unavailable", "err", err)
	}

	if err := applyWorkdir(cfg.workdir); err != nil {
		return fmt.Errorf("workdir: %w", err)
	}

	supervisor := buildSupervisor(cfg, provider, memDB, log, verbosity)

	sessions := memory.NewSessionStore(0)
	tree := memory.NewConversationTree()
	var channels []channel.Channel

	// Interactive mode: start CLI unless --daemon is set or stdin is not a TTY.
	useCLI := interactive || (!daemon && isTerminal())
	if useCLI {
		cliCh, err := cli.New("ua> ")
		if err != nil {
			return fmt.Errorf("cli channel: %w", err)
		}
		defer cliCh.Close()
		channels = append(channels, cliCh)
	}

	// Telegram channel: enabled when TELEGRAM_BOT_TOKEN is set.
	if cfg.telegramToken != "" {
		tgCh, err := telegram.New(cfg.telegramToken)
		if err != nil {
			return fmt.Errorf("telegram channel: %w", err)
		}
		defer tgCh.Close()
		channels = append(channels, tgCh)
	}

	// Cron channel: enabled via CRON_ENABLED=true.
	if cfg.cronEnabled {
		cronContent := loadHeartbeatContent(cfg.heartbeatFile)
		cronCh, err := cron.New(cfg.memoryDB, cronContent, cfg.cronInterval)
		if err != nil {
			return fmt.Errorf("cron channel: %w", err)
		}
		defer cronCh.Close()
		channels = append(channels, cronCh)
	}

	if len(channels) == 0 {
		return fmt.Errorf("no channels configured; use --interactive, set TELEGRAM_BOT_TOKEN, or set CRON_ENABLED=true")
	}

	slog.Info("ua started",
		"model", cfg.model,
		"provider", cfg.llamaURL,
		"channels", len(channels),
		"daemon", daemon,
	)

	return runMultiChannel(ctx, cancel, channels, supervisor, sessions, tree)
}

// inboundEnvelope pairs an inbound message with its source channel and pre-computed session key.
type inboundEnvelope struct {
	ch         channel.Channel
	msg        *channel.InboundMessage
	sessionKey string
}

// runMultiChannel fans messages from all channels into a fixed-size goroutine pool.
// Each channel runs its own receive goroutine. The CLI channel handles /fork inline.
// Context cancellation propagates into all goroutines for clean shutdown.
func runMultiChannel(
	ctx context.Context,
	cancel context.CancelFunc,
	channels []channel.Channel,
	supervisor *multiagent.Supervisor,
	sessions *memory.SessionStore,
	tree *memory.ConversationTree,
) error {
	inbound := make(chan inboundEnvelope, workerPoolSize*2)
	router := &channel.SessionRouter{}

	var wg sync.WaitGroup
	for _, ch := range channels {
		ch := ch
		wg.Add(1)
		if ch.ID() == "cli" {
			go runCLIReceiver(ctx, cancel, ch, router, sessions, tree, inbound, &wg)
		} else {
			go runReceiver(ctx, ch, router, inbound, &wg)
		}
	}

	// Close inbound after all receivers exit so the range below terminates.
	go func() {
		wg.Wait()
		close(inbound)
	}()

	// sem limits concurrent agent invocations to workerPoolSize.
	sem := make(chan struct{}, workerPoolSize)
	for env := range inbound {
		env := env
		sem <- struct{}{} // acquire slot; blocks when pool is fully occupied
		go func() {
			defer func() { <-sem }()
			processMessage(ctx, env, supervisor, sessions, tree)
		}()
	}
	return nil
}

// runCLIReceiver is the receive goroutine for the CLI channel.
// It handles /fork inline, tracking the current session ID independently of msg.SessionID.
func runCLIReceiver(
	ctx context.Context,
	cancel context.CancelFunc,
	ch channel.Channel,
	router *channel.SessionRouter,
	sessions *memory.SessionStore,
	tree *memory.ConversationTree,
	inbound chan<- inboundEnvelope,
	wg *sync.WaitGroup,
) {
	defer wg.Done()
	currentSessionID := ch.ID() // "cli"; updated on /fork

	for {
		msg, err := ch.Receive(ctx)
		if err != nil {
			// Ctrl+C / EOF in the interactive CLI should terminate the whole process,
			// even if other channels (cron/telegram) are enabled.
			if ctx.Err() == nil {
				cancel()
			}
			return
		}

		if strings.TrimSpace(msg.Content) == "/fork" {
			newID := fmt.Sprintf("%s-fork-%d", currentSessionID, time.Now().UnixMilli())
			parentKey := router.Key(ch.ID(), currentSessionID)
			newKey := router.Key(ch.ID(), newID)

			// Ensure the parent node exists in the tree before forking.
			if _, ok := tree.Get(parentKey); !ok {
				conv := sessions.GetOrCreate(parentKey)
				tree.Add(&memory.ConversationNode{
					ID:        parentKey,
					Conv:      conv,
					CreatedAt: time.Now(),
				})
			}

			node, forkErr := tree.Fork(parentKey, newKey)
			if forkErr != nil {
				_ = ch.Send(ctx, &channel.OutboundMessage{
					SessionID: msg.SessionID,
					Content:   fmt.Sprintf("fork failed: %v", forkErr),
				})
				continue
			}
			sessions.Put(newKey, node.Conv)
			currentSessionID = newID
			_ = ch.Send(ctx, &channel.OutboundMessage{
				SessionID: msg.SessionID,
				Content:   fmt.Sprintf("forked → session %s", newKey),
			})
			continue
		}

		if msg.Content == "" {
			continue
		}

		key := router.Key(ch.ID(), currentSessionID)
		select {
		case inbound <- inboundEnvelope{ch: ch, msg: msg, sessionKey: key}:
		case <-ctx.Done():
			return
		}
	}
}

// runReceiver is the receive goroutine for non-CLI channels.
// Session keys are computed as router.Key(ch.ID(), msg.SessionID).
func runReceiver(
	ctx context.Context,
	ch channel.Channel,
	router *channel.SessionRouter,
	inbound chan<- inboundEnvelope,
	wg *sync.WaitGroup,
) {
	defer wg.Done()

	for {
		msg, err := ch.Receive(ctx)
		if err != nil {
			return
		}
		if msg.Content == "" {
			continue
		}
		key := router.Key(ch.ID(), msg.SessionID)
		select {
		case inbound <- inboundEnvelope{ch: ch, msg: msg, sessionKey: key}:
		case <-ctx.Done():
			return
		}
	}
}

// processMessage runs the agent loop for a single inbound message.
// Called from goroutine pool workers; must be safe for concurrent use.
func processMessage(
	ctx context.Context,
	env inboundEnvelope,
	supervisor *multiagent.Supervisor,
	sessions *memory.SessionStore,
	tree *memory.ConversationTree,
) {
	conv := sessions.GetOrCreate(env.sessionKey)

	// Register new sessions in the tree.
	if _, ok := tree.Get(env.sessionKey); !ok {
		tree.Add(&memory.ConversationNode{
			ID:        env.sessionKey,
			Conv:      conv,
			CreatedAt: time.Now(),
		})
	}

	conv.Append(core.Message{Role: core.RoleUser, Content: env.msg.Content})

	result, err := supervisor.Run(ctx, conv)
	if err != nil {
		if ctx.Err() != nil {
			return
		}
		_ = env.ch.Send(ctx, &channel.OutboundMessage{
			SessionID: env.msg.SessionID,
			Content:   fmt.Sprintf("error: %v", err),
		})
		return
	}

	sessions.Put(env.sessionKey, result)

	// Deliver the last assistant message.
	for i := len(result.Messages) - 1; i >= 0; i-- {
		if result.Messages[i].Role == core.RoleAssistant {
			_ = env.ch.Send(ctx, &channel.OutboundMessage{
				SessionID: env.msg.SessionID,
				Content:   result.Messages[i].Content,
			})
			break
		}
	}
}

// ---- wiring helpers ----------------------------------------------------------

// fileConfig holds values read from the JSON config file (~/.micro-agent/config.json).
// Env vars always take precedence over these values.
type fileConfig struct {
	LlamaURL       string `json:"llama_url"`
	Model          string `json:"agent_model"`
	MaxTokens      *int   `json:"agent_max_tokens"`
	ShellExec      *bool  `json:"shell_exec"`
	Workdir        string `json:"workdir"`
	MemoryDB       string `json:"memory_db"`
	BraveAPIKey    string `json:"brave_api_key"`
	LogFile        string `json:"log_file"`
	TelegramToken  string `json:"telegram_bot_token"`
	TelegramChatID int64  `json:"telegram_chat_id"`
	CronEnabled    *bool  `json:"cron_enabled"`
	HeartbeatFile  string `json:"heartbeat_file"`
	CronInterval   string `json:"cron_interval"`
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
	llamaURL       string
	model          string
	maxTokens      int
	shellExec      bool
	workdir        string
	memoryDB       string
	braveAPIKey    string
	logFile        string
	telegramToken  string
	telegramChatID int64
	cronEnabled    bool
	heartbeatFile  string
	cronInterval   time.Duration
}

func loadConfig(fc fileConfig) config {
	logFile := expandPath(envOr("LOG_FILE", strOr(fc.LogFile, "~/.micro-agent/ua.log")))

	return config{
		llamaURL:       envOr("LLAMA_URL", strOr(fc.LlamaURL, "http://localhost:8080")),
		model:          envOr("AGENT_MODEL", strOr(fc.Model, "default")),
		maxTokens:      envInt("AGENT_MAX_TOKENS", intPtrOr(fc.MaxTokens, 8192)),
		shellExec:      envBool("SHELL_EXEC", boolPtrOr(fc.ShellExec, false)),
		workdir:        expandPath(envOr("WORKDIR", strOr(fc.Workdir, "~/.micro-agent/workdir"))),
		memoryDB:       expandPath(envOr("MEMORY_DB", strOr(fc.MemoryDB, "~/.micro-agent/mem.db"))),
		braveAPIKey:    envOr("BRAVE_API_KEY", fc.BraveAPIKey),
		logFile:        logFile,
		telegramToken:  envOr("TELEGRAM_BOT_TOKEN", fc.TelegramToken),
		telegramChatID: envInt64("TELEGRAM_CHAT_ID", fc.TelegramChatID),
		cronEnabled:    envBool("CRON_ENABLED", boolPtrOr(fc.CronEnabled, false)),
		heartbeatFile:  envOr("HEARTBEAT_FILE", strOr(fc.HeartbeatFile, "HEARTBEAT.md")),
		cronInterval:   parseDuration(envOr("CRON_INTERVAL", fc.CronInterval), time.Minute),
	}
}

// expandPath expands a leading "~" to the user's home directory and then
// expands any remaining $VAR / ${VAR} references via os.ExpandEnv.
func expandPath(p string) string {
	if p == "~" {
		return os.Getenv("HOME")
	}
	if strings.HasPrefix(p, "~/") {
		p = os.Getenv("HOME") + p[1:]
	}
	return os.ExpandEnv(p)
}

func buildSupervisor(cfg config, provider *llamacpp.Provider, mem core.MemoryStore, log *slog.Logger, verbosity int) *multiagent.Supervisor {
	model := core.ModelConfig{
		Provider:    provider,
		Name:        cfg.model,
		MaxTokens:   cfg.maxTokens,
		Temperature: 0.7,
	}

	supervisorTools := []core.Tool{
		tools.NewReadFile(),
		//tools.NewWriteFile(),
		//tools.NewEditFile(),
		tools.NewListDir(),
		tools.NewShellExec(cfg.shellExec),
		//tools.NewRunTests(),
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
	if cfg.telegramToken != "" {
		supervisorTools = append(supervisorTools,
			tools.NewTelegramSend(cfg.telegramToken, cfg.telegramChatID),
		)
	}

	var callbacks core.CallbackChain
	if verbosity > 0 {
		callbacks = core.CallbackChain{core.NewLogCallback(log, verbosity)}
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
	//pool.Register("code", multiagent.NewCodeAgent(model))
	//pool.Register("shell", multiagent.NewShellAgent(model))
	//pool.Register("write", multiagent.NewWriteAgent(model))
	//pool.Register("data", multiagent.NewDataAgent(model))
	if cfg.braveAPIKey != "" {
		pool.Register("research", multiagent.NewResearchAgent(model, tools.NewBraveBackend(cfg.braveAPIKey)))
	}

	routerRules := map[string][]string{
		//"code":  {"implement", "fix", "refactor", "code", "build"},
		//"shell": {"run", "execute", "install", "deploy", "build command"},
		//"write": {"draft", "proofread", "document", "summarize"},
		//"data":  {"analyse", "analyze", "parse", "transform", "csv", "json data"},
	}
	if cfg.braveAPIKey != "" {
		//routerRules["research"] = []string{"search the web", "find online", "look up", "who is", "what is"}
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

// applyWorkdir creates dir if it does not exist and chdirs into it.
// All relative-path operations by this process and its children resolve from dir.
func applyWorkdir(dir string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("mkdir %s: %w", dir, err)
	}
	return os.Chdir(dir)
}

// ---- mode and env helpers ---------------------------------------------------

// parseMode returns the runtime mode flags parsed from os.Args.
// --interactive forces the CLI channel even when stdin is not a TTY.
// --daemon forces headless mode regardless of TTY state.
func parseMode() (interactive, daemon bool) {
	for _, arg := range os.Args[1:] {
		switch arg {
		case "--daemon", "-daemon":
			daemon = true
		case "--interactive", "-interactive":
			interactive = true
		}
	}
	return
}

// isTerminal reports whether stdin is attached to an interactive terminal.
func isTerminal() bool {
	fi, err := os.Stdin.Stat()
	if err != nil {
		return false
	}
	return fi.Mode()&os.ModeCharDevice != 0
}

// loadHeartbeatContent reads the cron tick message content from path.
// Falls back to a built-in prompt when path is empty or the file cannot be read.
func loadHeartbeatContent(path string) string {
	if path == "" {
		path = "HEARTBEAT.md"
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return "HEARTBEAT: periodic agent tick. Review current goals and continue autonomous work."
	}
	return strings.TrimSpace(string(data))
}

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func strOr(s, def string) string {
	if s != "" {
		return s
	}
	return def
}

func envInt(key string, fallback int) int {
	if v := os.Getenv(key); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			return n
		}
	}
	return fallback
}

func envInt64(key string, fallback int64) int64 {
	if v := os.Getenv(key); v != "" {
		if n, err := strconv.ParseInt(v, 10, 64); err == nil {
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

func intPtrOr(p *int, def int) int {
	if p != nil {
		return *p
	}
	return def
}

func boolPtrOr(p *bool, def bool) bool {
	if p != nil {
		return *p
	}
	return def
}

func parseDuration(s string, fallback time.Duration) time.Duration {
	if s == "" {
		return fallback
	}
	d, err := time.ParseDuration(s)
	if err != nil {
		return fallback
	}
	return d
}
