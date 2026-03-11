// Package config loads application configuration from a JSON file and environment variables.
// Env vars take precedence over file values. File path is $UA_CONFIG or ~/.micro-agent/config.json.
package config

import (
	"encoding/json"
	"os"
	"strconv"
	"strings"
	"time"
)

// Config holds resolved configuration used by the application.
// All paths are expanded (~ and $VAR); durations are parsed.
type Config struct {
	LlamaURL            string
	Model               string
	MaxTokens           int
	MaxMessages         int
	CompactionStrategy  string
	CompactionThreshold int
	ShellExec           bool
	Workdir             string
	MemoryDB            string
	BraveAPIKey         string
	LogFile             string
	TelegramToken       string
	TelegramChatID      int64
	CronEnabled         bool
	HeartbeatFile       string
	CronInterval        time.Duration
}

// fileConfig holds values decoded from the JSON config file.
type fileConfig struct {
	LlamaURL            string `json:"llama_url"`
	Model               string `json:"agent_model"`
	MaxTokens           *int   `json:"agent_max_tokens"`
	MaxMessages         *int   `json:"agent_max_messages"`
	CompactionStrategy  string `json:"compaction_strategy"`
	CompactionThreshold *int   `json:"compaction_threshold"`
	ShellExec           *bool  `json:"shell_exec"`
	Workdir             string `json:"workdir"`
	MemoryDB            string `json:"memory_db"`
	BraveAPIKey         string `json:"brave_api_key"`
	LogFile             string `json:"log_file"`
	TelegramToken       string `json:"telegram_bot_token"`
	TelegramChatID      int64  `json:"telegram_chat_id"`
	CronEnabled         *bool  `json:"cron_enabled"`
	HeartbeatFile       string `json:"heartbeat_file"`
	CronInterval        string `json:"cron_interval"`
}

// Load reads the config file (if present) and overlays environment variables.
// Missing or unreadable config file is ignored. Returns a fully resolved Config.
func Load() Config {
	path := envOr("UA_CONFIG", expandPath("$HOME/.micro-agent/config.json"))
	data, err := os.ReadFile(path)
	if err != nil {
		return resolve(fileConfig{})
	}
	var fc fileConfig
	_ = json.Unmarshal(data, &fc)
	return resolve(fc)
}

func resolve(fc fileConfig) Config {
	logFile := expandPath(envOr("LOG_FILE", strOr(fc.LogFile, "~/.micro-agent/ua.log")))
	maxTokens := envInt("AGENT_MAX_TOKENS", intPtrOr(fc.MaxTokens, 8192))
	maxMessages := envInt("AGENT_MAX_MESSAGES", intPtrOr(fc.MaxMessages, 0))
	compactionStrategy := envOr("COMPACTION_STRATEGY", strOr(fc.CompactionStrategy, "truncate"))
	compactionThreshold := envInt("COMPACTION_THRESHOLD", intPtrOr(fc.CompactionThreshold, 0))
	if compactionThreshold <= 0 {
		compactionThreshold = int(0.75 * float64(maxTokens))
	}

	return Config{
		LlamaURL:            envOr("LLAMA_URL", strOr(fc.LlamaURL, "http://localhost:8080")),
		Model:               envOr("AGENT_MODEL", strOr(fc.Model, "default")),
		MaxTokens:            maxTokens,
		MaxMessages:          maxMessages,
		CompactionStrategy:   compactionStrategy,
		CompactionThreshold:  compactionThreshold,
		ShellExec:            envBool("SHELL_EXEC", boolPtrOr(fc.ShellExec, false)),
		Workdir:              expandPath(envOr("WORKDIR", strOr(fc.Workdir, "~/.micro-agent/workdir"))),
		MemoryDB:             expandPath(envOr("MEMORY_DB", strOr(fc.MemoryDB, "~/.micro-agent/mem.db"))),
		BraveAPIKey:          envOr("BRAVE_API_KEY", fc.BraveAPIKey),
		LogFile:              logFile,
		TelegramToken:        envOr("TELEGRAM_BOT_TOKEN", fc.TelegramToken),
		TelegramChatID:       envInt64("TELEGRAM_CHAT_ID", fc.TelegramChatID),
		CronEnabled:          envBool("CRON_ENABLED", boolPtrOr(fc.CronEnabled, false)),
		HeartbeatFile:        envOr("HEARTBEAT_FILE", strOr(fc.HeartbeatFile, "HEARTBEAT.md")),
		CronInterval:         parseDuration(envOr("CRON_INTERVAL", fc.CronInterval), time.Minute),
	}
}

// expandPath expands a leading "~" to $HOME, then os.ExpandEnv for the rest.
func expandPath(p string) string {
	if p == "~" {
		return os.Getenv("HOME")
	}
	if strings.HasPrefix(p, "~/") {
		p = os.Getenv("HOME") + p[1:]
	}
	return os.ExpandEnv(p)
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
