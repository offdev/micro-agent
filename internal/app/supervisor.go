package app

import (
	"log/slog"
	"os"
	"path/filepath"
	"strings"

	"offdev/micro-agent-go/internal/config"
	"offdev/micro-agent-go/internal/core"
	"offdev/micro-agent-go/internal/multiagent"
	"offdev/micro-agent-go/internal/provider/llamacpp"
	"offdev/micro-agent-go/internal/tools"
)

const fallbackInstructions = "Your name is Mu. You are a smart general-purpose assistant."

func loadSystemInstructions(cfg config.Config) string {
	path := filepath.Join(filepath.Dir(cfg.Workdir), "SYSTEM.md")
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(data))
}

func loadAgentsMD(cfg config.Config) string {
	path := filepath.Join(cfg.Workdir, "AGENTS.md")
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(data))
}

func buildSupervisor(
	cfg config.Config,
	provider *llamacpp.Provider,
	mem core.MemoryStore,
	log *slog.Logger,
	verbosity int,
) *multiagent.Supervisor {
	model := core.ModelConfig{
		Provider:    provider,
		Name:        cfg.Model,
		MaxTokens:   cfg.MaxTokens,
		Temperature: 0.7,
	}

	supervisorTools := []core.Tool{
		tools.NewReadFile(),
		tools.NewListDir(),
		//tools.NewShellExec(cfg.ShellExec),
		//tools.NewWebFetch(),
	}
	if mem != nil {
		supervisorTools = append(supervisorTools,
			tools.NewMemorySave(mem),
			tools.NewMemorySearch(mem),
			tools.NewMemoryDelete(mem),
		)
	}
	if cfg.BraveAPIKey != "" {
		supervisorTools = append(supervisorTools,
			tools.NewWebSearch(tools.NewBraveBackend(cfg.BraveAPIKey)),
		)
	}
	if cfg.TelegramToken != "" {
		supervisorTools = append(supervisorTools,
			tools.NewTelegramSend(cfg.TelegramToken, cfg.TelegramChatID),
		)
	}

	var callbacks core.CallbackChain
	if verbosity > 0 {
		callbacks = core.CallbackChain{core.NewLogCallback(log, verbosity)}
	}

	instructions := fallbackInstructions
	if s := loadSystemInstructions(cfg); s != "" {
		instructions = s
	}
	if a := loadAgentsMD(cfg); a != "" {
		instructions += "\n" + a
	}

	supervisorAgent := &core.Agent{
		ID:           "ua",
		Instructions: instructions,
		Model:        model,
		Tools:        supervisorTools,
		Memory:       mem,
		Callbacks:    callbacks,
	}

	pool := multiagent.NewPool()
	if cfg.BraveAPIKey != "" {
		pool.Register("research", multiagent.NewResearchAgent(model, tools.NewBraveBackend(cfg.BraveAPIKey)))
	}

	routerRules := map[string][]string{}
	return multiagent.New(supervisorAgent, pool, multiagent.NewKeywordRouter(routerRules))
}
