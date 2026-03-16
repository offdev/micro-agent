package tools

import (
	"offdev/micro-agent-go/internal/core"
	"offdev/micro-agent-go/internal/tools/filesystem"
	"offdev/micro-agent-go/internal/tools/memorytool"
	"offdev/micro-agent-go/internal/tools/shell"
	"offdev/micro-agent-go/internal/tools/telegramtool"
	"offdev/micro-agent-go/internal/tools/web"
)

// ShellExecTool is re-exported to preserve the public type used by callers.
type ShellExecTool = shell.ShellExecTool

// NewReadFile returns a tool that reads and returns the contents of a file.
func NewReadFile() core.Tool { return filesystem.NewReadFile() }

// NewWriteFile returns a tool that writes content to a file, creating it if needed.
func NewWriteFile() core.Tool { return filesystem.NewWriteFile() }

// NewAppendFile returns a tool that appends content to a file without loading the full file.
func NewAppendFile() core.Tool { return filesystem.NewAppendFile() }

// NewEditFile returns a tool that replaces the first occurrence of old_text with new_text in a file.
func NewEditFile() core.Tool { return filesystem.NewEditFile() }

// NewListDir returns a tool that lists the entries of a directory.
func NewListDir() core.Tool { return filesystem.NewListDir() }

// NewMemorySave returns a tool that saves a key/value entry to the agent's long-term memory.
func NewMemorySave(store core.MemoryStore) core.Tool { return memorytool.NewMemorySave(store) }

// NewMemorySearch returns a tool that searches long-term memory for relevant entries.
func NewMemorySearch(store core.MemoryStore) core.Tool { return memorytool.NewMemorySearch(store) }

// NewMemoryDelete returns a tool that removes an entry from long-term memory by key.
func NewMemoryDelete(store core.MemoryStore) core.Tool { return memorytool.NewMemoryDelete(store) }

// NewShellExec returns a shell_exec tool. Pass enabled=true only in deployments where
// shell execution has been explicitly authorised.
func NewShellExec(enabled bool) *ShellExecTool { return shell.NewShellExec(enabled) }

// NewTelegramSend returns a tool that sends messages via the Telegram Bot API.
// token is the bot token (TELEGRAM_BOT_TOKEN).
// defaultChatID, when non-zero, is used when the caller omits chat_id.
func NewTelegramSend(token string, defaultChatID int64) core.Tool {
	return telegramtool.NewTelegramSend(token, defaultChatID)
}

// NewWebFetch returns a tool that downloads a URL and returns its plain-text content.
func NewWebFetch() core.Tool { return web.NewWebFetch() }

// NewBrowserSearch returns a tool that performs a web search via Browserless.
func NewBrowserSearch(baseURL string) core.Tool { return web.NewBrowserSearch(baseURL) }

// NewBrowserContent returns a tool that fetches rendered page content via Browserless.
func NewBrowserContent(baseURL string) core.Tool { return web.NewBrowserContent(baseURL) }

// NewBrowserScreenshot returns a tool that captures PNG screenshots via Browserless.
func NewBrowserScreenshot(baseURL string) core.Tool { return web.NewBrowserScreenshot(baseURL) }
