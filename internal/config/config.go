// Package config loads application configuration from a JSON file and environment variables.
// Env vars take precedence over file values. File path is $UA_CONFIG or ~/.micro-agent/config.json.
// Config file uses a nested schema; see docs/config.md and examples/config.json.
package config

import (
	"encoding/json"
	"fmt"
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
	TopP                float32
	TopK                int
	MinP                float32
	PresencePenalty     float32
	RepetitionPenalty   float32
	MaxMessages         int
	CompactionStrategy  string
	CompactionThreshold int
	ShellExec           bool
	Workdir             string
	MemoryDB            string
	MemoryEmbed         bool
	MilvusAddr          string
	MilvusUsername      string
	MilvusPassword      string
	MilvusDBName        string
	MilvusCollection    string
	BrowserlessURL      string
	LogFile             string
	TelegramToken       string
	TelegramChatID      int64
	CronEnabled         bool
	HeartbeatFile       string
	CronInterval        time.Duration
	HTTPChannelEnabled  bool
	HTTPListen          string
	HTTPToken           string
}

// fileConfig holds the nested JSON config file structure.
type fileConfig struct {
	Default  *defaultSection  `json:"default"`
	LlamaCpp *llamacppSection `json:"llamacpp"`
	Memory   *memorySection   `json:"memory"`
	Channels *channelsSection `json:"channels"`
	Tools    *toolsSection    `json:"tools"`
}

type defaultSection struct {
	Provider            string   `json:"provider"`
	Model               string   `json:"model"`
	BaseURL             string   `json:"base_url"`
	MaxTokens           *int     `json:"max_tokens"`
	MaxMessages         *int     `json:"max_messages"`
	CompactionStrategy  string   `json:"compaction_strategy"`
	CompactionThreshold *int     `json:"compaction_threshold"`
	Workdir             string   `json:"workdir"`
	LogFile             string   `json:"log_file"`
	ShellExec           *bool    `json:"shell_exec"`
	TopP                *float64 `json:"top_p"`
	TopK                *int     `json:"top_k"`
	MinP                *float64 `json:"min_p"`
	PresencePenalty     *float64 `json:"presence_penalty"`
	RepetitionPenalty   *float64 `json:"repetition_penalty"`
}

type llamacppSection struct {
	Host string `json:"host"`
	Port int    `json:"port"`
}

type memorySection struct {
	Backend        string `json:"backend"`
	Path           string `json:"path"`
	Embed          *bool  `json:"embed"`
	MilvusAddr     string `json:"milvus_addr"`
	MilvusUsername string `json:"milvus_username"`
	MilvusPassword string `json:"milvus_password"`
	MilvusDBName   string `json:"milvus_db"`
	MilvusColl     string `json:"milvus_collection"`
}

type channelsSection struct {
	Telegram *telegramSection `json:"telegram"`
	Cron     *cronSection     `json:"cron"`
	HTTP     *httpSection     `json:"http"`
}

type telegramSection struct {
	Token  string `json:"token"`
	ChatID int64  `json:"chat_id"`
}

type cronSection struct {
	Enabled       *bool  `json:"enabled"`
	Interval      string `json:"interval"`
	HeartbeatFile string `json:"heartbeat_file"`
}

type httpSection struct {
	Enabled *bool  `json:"enabled"`
	Listen  string `json:"listen"`
	Token   string `json:"token"`
}

type toolsSection struct {
	BrowserlessURL string `json:"browserless_url"`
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
	if err := json.Unmarshal(data, &fc); err != nil {
		return resolve(fileConfig{})
	}
	return resolve(fc)
}

func resolve(fc fileConfig) Config {
	def := fc.Default
	if def == nil {
		def = &defaultSection{}
	}

	baseURL := envOr("LLAMA_URL", def.BaseURL)
	if baseURL == "" && fc.LlamaCpp != nil {
		host := fc.LlamaCpp.Host
		if host == "" {
			host = "127.0.0.1"
		}
		port := fc.LlamaCpp.Port
		if port == 0 {
			port = 8080
		}
		baseURL = fmt.Sprintf("http://%s:%d", host, port)
	}
	baseURL = strOr(baseURL, "http://localhost:8080")

	memPath := "~/.micro-agent/mem.db"
	if fc.Memory != nil && fc.Memory.Path != "" {
		memPath = fc.Memory.Path
	}

	logFile := expandPath(envOr("LOG_FILE", strOr(def.LogFile, "~/.micro-agent/ua.log")))
	maxTokens := envInt("AGENT_MAX_TOKENS", intPtrOr(def.MaxTokens, 8192))
	maxMessages := envInt("AGENT_MAX_MESSAGES", intPtrOr(def.MaxMessages, 0))
	compactionStrategy := envOr("COMPACTION_STRATEGY", strOr(def.CompactionStrategy, "truncate"))
	compactionThreshold := envInt("COMPACTION_THRESHOLD", intPtrOr(def.CompactionThreshold, 0))
	if compactionThreshold <= 0 {
		compactionThreshold = int(0.75 * float64(maxTokens))
	}

	workdir := expandPath(envOr("WORKDIR", strOr(def.Workdir, "~/.micro-agent/workdir")))
	memoryDB := expandPath(envOr("MEMORY_DB", memPath))
	memoryEmbedDefault := true
	if fc.Memory != nil && fc.Memory.Embed != nil {
		memoryEmbedDefault = *fc.Memory.Embed
	}
	memoryEmbed := envBool("MEMORY_EMBED", memoryEmbedDefault)

	var milvusAddr, milvusUser, milvusPass, milvusDB, milvusColl string
	if fc.Memory != nil {
		milvusAddr = fc.Memory.MilvusAddr
		milvusUser = fc.Memory.MilvusUsername
		milvusPass = fc.Memory.MilvusPassword
		milvusDB = fc.Memory.MilvusDBName
		milvusColl = fc.Memory.MilvusColl
	}
	milvusAddr = envOr("MILVUS_ADDR", milvusAddr)
	milvusUser = envOr("MILVUS_USERNAME", milvusUser)
	milvusPass = envOr("MILVUS_PASSWORD", milvusPass)
	milvusDB = envOr("MILVUS_DB", milvusDB)
	milvusColl = envOr("MILVUS_COLLECTION", milvusColl)

	browserlessURL := ""
	if fc.Tools != nil {
		browserlessURL = fc.Tools.BrowserlessURL
	}
	browserlessURL = envOr("BROWSERLESS_URL", browserlessURL)

	model := envOr("AGENT_MODEL", strOr(def.Model, "default"))
	shellExec := envBool("SHELL_EXEC", boolPtrOr(def.ShellExec, false))
	topP := float32(envFloat("AGENT_TOP_P", float64PtrOr(def.TopP, 0)))
	topK := envInt("AGENT_TOP_K", intPtrOr(def.TopK, 0))
	minP := float32(envFloat("AGENT_MIN_P", float64PtrOr(def.MinP, 0)))
	presencePenalty := float32(envFloat("AGENT_PRESENCE_PENALTY", float64PtrOr(def.PresencePenalty, 0)))
	repetitionPenalty := float32(envFloat("AGENT_REPETITION_PENALTY", float64PtrOr(def.RepetitionPenalty, 0)))

	var telegramToken string
	var telegramChatID int64
	if fc.Channels != nil && fc.Channels.Telegram != nil {
		telegramToken = fc.Channels.Telegram.Token
		telegramChatID = fc.Channels.Telegram.ChatID
	}
	telegramToken = envOr("TELEGRAM_BOT_TOKEN", telegramToken)
	telegramChatID = envInt64("TELEGRAM_CHAT_ID", telegramChatID)

	cronEnabled := false
	heartbeatFile := "HEARTBEAT.md"
	cronInterval := "1m"
	httpEnabled := false
	httpListen := "127.0.0.1:8765"
	httpToken := ""
	if fc.Channels != nil && fc.Channels.Cron != nil {
		cronEnabled = boolPtrOr(fc.Channels.Cron.Enabled, false)
		heartbeatFile = strOr(fc.Channels.Cron.HeartbeatFile, heartbeatFile)
		cronInterval = strOr(fc.Channels.Cron.Interval, cronInterval)
	}
	if fc.Channels != nil && fc.Channels.HTTP != nil {
		httpEnabled = boolPtrOr(fc.Channels.HTTP.Enabled, false)
		httpListen = strOr(fc.Channels.HTTP.Listen, httpListen)
		httpToken = fc.Channels.HTTP.Token
	}
	cronEnabled = envBool("CRON_ENABLED", cronEnabled)
	heartbeatFile = envOr("HEARTBEAT_FILE", heartbeatFile)
	cronIntervalParsed := parseDuration(envOr("CRON_INTERVAL", cronInterval), time.Minute)
	httpEnabled = envBool("HTTP_CHANNEL_ENABLED", httpEnabled)
	httpListen = envOr("HTTP_CHANNEL_LISTEN", httpListen)
	httpToken = envOr("HTTP_CHANNEL_TOKEN", httpToken)

	return Config{
		LlamaURL:            baseURL,
		Model:               model,
		MaxTokens:           maxTokens,
		TopP:                topP,
		TopK:                topK,
		MinP:                minP,
		PresencePenalty:     presencePenalty,
		RepetitionPenalty:   repetitionPenalty,
		MaxMessages:         maxMessages,
		CompactionStrategy:  compactionStrategy,
		CompactionThreshold: compactionThreshold,
		ShellExec:           shellExec,
		Workdir:             workdir,
		MemoryDB:            memoryDB,
		MemoryEmbed:         memoryEmbed,
		MilvusAddr:          milvusAddr,
		MilvusUsername:      milvusUser,
		MilvusPassword:      milvusPass,
		MilvusDBName:        milvusDB,
		MilvusCollection:    milvusColl,
		BrowserlessURL:      browserlessURL,
		LogFile:             logFile,
		TelegramToken:       telegramToken,
		TelegramChatID:      telegramChatID,
		CronEnabled:         cronEnabled,
		HeartbeatFile:       heartbeatFile,
		CronInterval:        cronIntervalParsed,
		HTTPChannelEnabled:  httpEnabled,
		HTTPListen:          httpListen,
		HTTPToken:           httpToken,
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

func envFloat(key string, fallback float64) float64 {
	if v := os.Getenv(key); v != "" {
		if f, err := strconv.ParseFloat(v, 64); err == nil {
			return f
		}
	}
	return fallback
}

func float64PtrOr(p *float64, def float64) float64 {
	if p != nil {
		return *p
	}
	return def
}
