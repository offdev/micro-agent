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
// Configuration file: nested JSON at $UA_CONFIG or ~/.micro-agent/config.json.
// See examples/config.json for the full schema (default, llamacpp, memory, channels, tools).
// Missing or invalid file falls back to defaults; env vars override file values.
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
//	HTTP_CHANNEL_ENABLED   enable HTTP chat channel           (default: false)
//	HTTP_CHANNEL_LISTEN    HTTP listen address                (default: 127.0.0.1:8765)
//	HTTP_CHANNEL_TOKEN     optional shared secret for /api/chat (X-UA-Token header)
//
// Tool restriction flags (apply to supervisor and any sub-agents):
//
//	--no-fs-io   disable destructive filesystem tools (write_file, edit_file, shell_exec)
//	--no-web     disable browser tools (browser_search, browser_content, browser_screenshot)
//	--no-spawn   disable spawn_agent tool (no sub-agents)
package main

import (
	"context"
	"fmt"
	"os"
	"strings"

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
	noFsIO, noWeb, noSpawn := parseToolFlags()
	agentID := parseAgentFlag()
	cfg := config.Load()

	_, closeLog := logger.Setup(verbosity, cfg.LogFile, daemon)
	defer closeLog()

	return app.Run(context.Background(), cfg, interactive, daemon, verbosity, noFsIO, noWeb, noSpawn, agentID)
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

// parseToolFlags returns tool restriction flags from os.Args.
func parseToolFlags() (noFsIO, noWeb, noSpawn bool) {
	for _, arg := range os.Args[1:] {
		switch arg {
		case "--no-fs":
			noFsIO = true
		case "--no-web":
			noWeb = true
		case "--no-spawn":
			noSpawn = true
		case "--safe":
			noFsIO = true
			noWeb = true
			noSpawn = true
		}
	}
	return
}

// parseAgentFlag returns the value of the optional --agent flag, when present.
// Supported forms:
//
//	--agent=name
//	-agent=name
func parseAgentFlag() string {
	for _, arg := range os.Args[1:] {
		if strings.HasPrefix(arg, "--agent=") {
			return strings.TrimPrefix(arg, "--agent=")
		}
		if strings.HasPrefix(arg, "-agent=") {
			return strings.TrimPrefix(arg, "-agent=")
		}
	}
	return ""
}
