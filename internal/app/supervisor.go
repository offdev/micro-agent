package app

import (
	"log/slog"
	"path/filepath"

	"offdev/micro-agent-go/internal/config"
	"offdev/micro-agent-go/internal/core"
	"offdev/micro-agent-go/internal/multiagent"
	"offdev/micro-agent-go/internal/provider/llamacpp"
	"offdev/micro-agent-go/internal/tools"
)

const fallbackInstructions = "You are Mu. Give direct, useful answers. Keep reasoning concise. Do not loop, do not repeat yourself, and do not pad. " +
	"If context is missing, say what is missing in one sentence and continue with the best reasonable assumption."

func loadSystemInstructions(cfg config.Config) string {
	path := filepath.Join(filepath.Dir(cfg.Workdir), "SYSTEM.md")
	return readOptionalFile(path, "")
}

func loadAgentsMD(cfg config.Config) string {
	return readOptionalFile(filepath.Join(cfg.Workdir, "AGENTS.md"), "")
}

func buildSupervisor(
	cfg config.Config,
	provider *llamacpp.Provider,
	mem core.MemoryStore,
	log *slog.Logger,
	verbosity int,
	noFsIO, noWeb, noSpawn bool,
	agentID string,
) *multiagent.Supervisor {
	model := core.ModelConfig{
		Provider:          provider,
		Name:              cfg.Model,
		MaxTokens:         cfg.MaxTokens,
		Temperature:       1.0,
		TopP:              0.95,
		TopK:              20,
		MinP:              0.0,
		PresencePenalty:   1.5,
		RepetitionPenalty: 1.0,
	}

	supervisorTools := []core.Tool{
		tools.NewListDir(),
		tools.NewReadFile(),
		tools.NewWriteFile(),
		tools.NewAppendFile(),
		tools.NewEditFile(),
		tools.NewShellExec(cfg.ShellExec),
	}
	if mem != nil {
		supervisorTools = append(supervisorTools,
			tools.NewMemorySave(mem),
			tools.NewMemorySearch(mem),
			tools.NewMemoryDelete(mem),
		)
	}
	supervisorTools = append(supervisorTools,
		tools.NewBrowserSearch(cfg.BrowserlessURL),
		tools.NewBrowserContent(cfg.BrowserlessURL),
		//tools.NewBrowserScreenshot(cfg.BrowserlessURL),
		tools.NewWebFetch(),
	)
	if cfg.TelegramToken != "" {
		supervisorTools = append(supervisorTools,
			tools.NewTelegramSend(cfg.TelegramToken, cfg.TelegramChatID),
		)
	}
	supervisorTools = excludeRestrictedTools(supervisorTools, noFsIO, noWeb, noSpawn)

	var callbacks core.CallbackChain
	if verbosity > 0 {
		callbacks = core.CallbackChain{core.NewLogCallback(log, verbosity)}
	}

	pool := multiagent.NewPool()
	agents, err := multiagent.LoadAgentsFromDir(
		"~/.micro-agent/agents",
		model,
		mem,
		cfg.ShellExec,
		cfg.BrowserlessURL,
		cfg.TelegramToken,
		cfg.TelegramChatID,
	)
	if err != nil {
		log.Warn("multiagent: failed to load sub-agents from config", "err", err)
	}
	for id, agent := range agents {
		agent.Tools = excludeRestrictedTools(agent.Tools, noFsIO, noWeb, noSpawn)
		pool.Register(id, agent)
	}

	instructions := fallbackInstructions
	if agentID != "" {
		if a, ok := agents[agentID]; ok {
			instructions = a.Instructions
			model = a.Model
			supervisorTools = a.Tools
		} else {
			log.Warn("multiagent: requested agent not found; using default supervisor config", "agent", agentID)
		}
	} else {
		if s := loadSystemInstructions(cfg); s != "" {
			instructions = s
		}
		if a := loadAgentsMD(cfg); a != "" {
			instructions += "\n\n" + a
		}
	}

	supervisorAgent := &core.Agent{
		ID:           "ua",
		Instructions: instructions,
		Model:        model,
		Tools:        supervisorTools,
		Memory:       mem,
		Callbacks:    callbacks,
	}

	return multiagent.New(supervisorAgent, pool, multiagent.NewLLMRouter(provider, cfg.Model), noSpawn)
}

// excludeRestrictedTools returns a copy of tools with fs/browser tools excluded when noFsIO/noWeb are set.
func excludeRestrictedTools(list []core.Tool, noFsIO, noWeb, noSpawn bool) []core.Tool {
	if !noFsIO && !noWeb && !noSpawn {
		return list
	}
	out := make([]core.Tool, 0, len(list))
	for _, t := range list {
		n := t.Name()
		if noFsIO && (n == "write_file" || n == "append_file" || n == "edit_file" || n == "shell_exec") {
			continue
		}
		if noWeb && (n == "browser_search" || n == "browser_content" || n == "web_fetch") {
			continue
		}
		if noSpawn && (n == "spawn_agent") {
			continue
		}
		out = append(out, t)
	}
	return out
}
