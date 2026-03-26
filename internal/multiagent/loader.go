package multiagent

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"

	"offdev/micro-agent-go/internal/core"
	"offdev/micro-agent-go/internal/tools"
)

// LoadAgentsFromDir discovers and constructs sub-agents from JSON+Markdown
// pairs under dir. Each <id>.json must have a matching <id>.md containing the
// system prompt. baseModel provides default model parameters which can be
// selectively overridden per agent.
//
// shellExecEnabled, browserlessURL, telegramToken, and telegramChatID are
// global capabilities used when wiring tools.
func LoadAgentsFromDir(
	dir string,
	baseModel core.ModelConfig,
	mem core.MemoryStore,
	shellExecEnabled bool,
	browserlessURL string,
	telegramToken string,
	telegramChatID int64,
) (map[string]*core.Agent, error) {
	resolvedDir := dir
	if strings.HasPrefix(dir, "~/") || dir == "~" {
		home, err := os.UserHomeDir()
		if err != nil {
			return nil, fmt.Errorf("resolve home dir: %w", err)
		}
		if dir == "~" {
			resolvedDir = home
		} else {
			resolvedDir = filepath.Join(home, dir[2:])
		}
	}

	entries, err := os.ReadDir(resolvedDir)
	if err != nil {
		if os.IsNotExist(err) {
			// Missing directory is not fatal; just means no sub-agents are configured.
			return map[string]*core.Agent{}, nil
		}
		return nil, fmt.Errorf("read agents dir %q: %w", resolvedDir, err)
	}

	agents := make(map[string]*core.Agent)
	logger := slog.Default()

	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		if filepath.Ext(name) != ".json" {
			continue
		}
		id := strings.TrimSuffix(name, ".json")
		jsonPath := filepath.Join(resolvedDir, name)
		mdPath := filepath.Join(resolvedDir, id+".md")

		cfgBytes, err := os.ReadFile(jsonPath)
		if err != nil {
			logger.Warn("multiagent: skip agent config (read json failed)", "id", id, "path", jsonPath, "err", err)
			continue
		}

		var cfg subAgentConfig
		if err := json.Unmarshal(cfgBytes, &cfg); err != nil {
			logger.Warn("multiagent: skip agent config (unmarshal failed)", "id", id, "path", jsonPath, "err", err)
			continue
		}

		if cfg.ID != "" && cfg.ID != id {
			logger.Warn("multiagent: skip agent config (id mismatch)", "file_id", id, "json_id", cfg.ID, "path", jsonPath)
			continue
		}

		instructions, err := os.ReadFile(mdPath)
		if err != nil {
			logger.Warn("multiagent: skip agent (missing markdown prompt)", "id", id, "path", mdPath, "err", err)
			continue
		}

		model := baseModel
		if cfg.Model != "" {
			model.Name = cfg.Model
		}
		if cfg.Temperature != nil {
			model.Temperature = *cfg.Temperature
		}
		if cfg.TopP != nil {
			model.TopP = *cfg.TopP
		}
		if cfg.TopK != nil {
			model.TopK = *cfg.TopK
		}
		if cfg.MinP != nil {
			model.MinP = *cfg.MinP
		}
		if cfg.PresencePenalty != nil {
			model.PresencePenalty = *cfg.PresencePenalty
		}
		if cfg.RepetitionPenalty != nil {
			model.RepetitionPenalty = *cfg.RepetitionPenalty
		}
		if cfg.ThinkingEnabled != nil {
			model.ThinkingEnabled = cfg.ThinkingEnabled
		}

		toolsList := buildToolsForConfig(cfg.Tools, mem, shellExecEnabled, browserlessURL, telegramToken, telegramChatID, logger)
		if len(toolsList) == 0 {
			logger.Warn("multiagent: agent has no tools configured", "id", id)
		}

		agent := &core.Agent{
			ID:           id,
			Instructions: string(instructions),
			Model:        model,
			Tools:        toolsList,
			Memory:       mem,
		}
		agents[id] = agent
	}

	return agents, nil
}

func buildToolsForConfig(
	toolNames []string,
	mem core.MemoryStore,
	shellExecEnabled bool,
	browserlessURL string,
	telegramToken string,
	telegramChatID int64,
	logger *slog.Logger,
) []core.Tool {
	if len(toolNames) == 0 {
		return nil
	}

	out := make([]core.Tool, 0, len(toolNames))

	for _, name := range toolNames {
		switch name {
		case "read_file":
			out = append(out, tools.NewReadFile())
		case "write_file":
			out = append(out, tools.NewWriteFile())
		case "append_file":
			out = append(out, tools.NewAppendFile())
		case "edit_file":
			out = append(out, tools.NewEditFile())
		case "list_dir":
			out = append(out, tools.NewListDir())
		case "shell_exec":
			if shellExecEnabled {
				out = append(out, tools.NewShellExec(true))
			}
		case "browser_search":
			if browserlessURL != "" {
				out = append(out, tools.NewBrowserSearch(browserlessURL))
			}
		case "browser_content":
			if browserlessURL != "" {
				out = append(out, tools.NewBrowserContent(browserlessURL))
			}
		case "web_fetch":
			out = append(out, tools.NewWebFetch())
		case "memory_save":
			if mem != nil {
				out = append(out, tools.NewMemorySave(mem))
			}
		case "memory_search":
			if mem != nil {
				out = append(out, tools.NewMemorySearch(mem))
			}
		case "memory_delete":
			if mem != nil {
				out = append(out, tools.NewMemoryDelete(mem))
			}
		case "telegram_send":
			if telegramToken != "" {
				out = append(out, tools.NewTelegramSend(telegramToken, telegramChatID))
			}
		default:
			logger.Warn("multiagent: unknown tool name in agent config", "tool", name)
		}
	}

	return out
}

