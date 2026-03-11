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
	"fmt"
	"os"

	"offdev/micro-agent-go/internal/app"
	"offdev/micro-agent-go/internal/config"
	"offdev/micro-agent-go/internal/logger"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintf(os.Stderr, "ua: %v\n", err)
		os.Exit(1)
	}
}

func run() error {
	verbosity := logger.ParseVerbosity()
	interactive, daemon := parseMode()
	cfg := config.Load()

	_, closeLog := logger.Setup(verbosity, cfg.LogFile, daemon)
	defer closeLog()

	return app.Run(context.Background(), cfg, interactive, daemon, verbosity)
}

// parseMode returns runtime mode flags from os.Args.
// --interactive forces the CLI channel; --daemon forces headless mode.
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
