package tools

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"offdev/micro-agent-go/internal/core"
)

const (
	telegramAPIBase   = "https://api.telegram.org/bot"
	telegramMaxMsg    = 4096
	telegramSendTimeout = 10 * time.Second
)

type telegramSendTool struct {
	apiURL        string
	client        *http.Client
	defaultChatID int64
}

type telegramSendReq struct {
	ChatID    int64  `json:"chat_id"`
	Text      string `json:"text"`
	ParseMode string `json:"parse_mode,omitempty"`
}

// NewTelegramSend returns a tool that sends messages via the Telegram Bot API.
// token is the bot token (TELEGRAM_BOT_TOKEN).
// defaultChatID, when non-zero, is used when the caller omits chat_id.
func NewTelegramSend(token string, defaultChatID int64) core.Tool {
	return &telegramSendTool{
		apiURL:        telegramAPIBase + token,
		client:        &http.Client{Timeout: telegramSendTimeout},
		defaultChatID: defaultChatID,
	}
}

func (t *telegramSendTool) Name() string { return "telegram_send" }

func (t *telegramSendTool) Description() string {
	if t.defaultChatID != 0 {
		return fmt.Sprintf("Send a Telegram message to a chat. chat_id defaults to %d when omitted. Optionally specify parse_mode as \"HTML\" or \"MarkdownV2\" for formatted messages.", t.defaultChatID)
	}
	return "Send a Telegram message to a chat. Requires the chat_id (numeric, as a string) and the message text. Optionally specify parse_mode as \"HTML\" or \"MarkdownV2\" for formatted messages."
}

func (t *telegramSendTool) Schema() json.RawMessage {
	if t.defaultChatID != 0 {
		return json.RawMessage(`{
			"type": "object",
			"properties": {
				"chat_id": {
					"type": "string",
					"description": "Numeric Telegram chat ID (e.g. \"123456789\" or \"-1001234567890\" for groups). Omit to use the configured default."
				},
				"text": {
					"type": "string",
					"description": "Message text to send. Truncated to 4096 characters if longer."
				},
				"parse_mode": {
					"type": "string",
					"enum": ["HTML", "MarkdownV2"],
					"description": "Optional formatting mode. Omit for plain text."
				}
			},
			"required": ["text"]
		}`)
	}
	return json.RawMessage(`{
		"type": "object",
		"properties": {
			"chat_id": {
				"type": "string",
				"description": "Numeric Telegram chat ID (e.g. \"123456789\" or \"-1001234567890\" for groups)"
			},
			"text": {
				"type": "string",
				"description": "Message text to send. Truncated to 4096 characters if longer."
			},
			"parse_mode": {
				"type": "string",
				"enum": ["HTML", "MarkdownV2"],
				"description": "Optional formatting mode. Omit for plain text."
			}
		},
		"required": ["chat_id", "text"]
	}`)
}

func (t *telegramSendTool) Execute(ctx context.Context, params json.RawMessage) (string, error) {
	var p struct {
		ChatID    string `json:"chat_id"`
		Text      string `json:"text"`
		ParseMode string `json:"parse_mode"`
	}
	if err := json.Unmarshal(params, &p); err != nil {
		return "", fmt.Errorf("telegram_send: invalid params: %w", err)
	}
	if p.Text == "" {
		return "", fmt.Errorf("telegram_send: text is required")
	}

	var chatID int64
	if p.ChatID != "" {
		var err error
		chatID, err = strconv.ParseInt(p.ChatID, 10, 64)
		if err != nil {
			return "", fmt.Errorf("telegram_send: invalid chat_id %q: %w", p.ChatID, err)
		}
	} else if t.defaultChatID != 0 {
		chatID = t.defaultChatID
	} else {
		return "", fmt.Errorf("telegram_send: chat_id is required")
	}

	text := p.Text
	if runes := []rune(text); len(runes) > telegramMaxMsg {
		text = string(runes[:telegramMaxMsg-1]) + "…"
	}

	body, err := json.Marshal(telegramSendReq{
		ChatID:    chatID,
		Text:      text,
		ParseMode: p.ParseMode,
	})
	if err != nil {
		return "", fmt.Errorf("telegram_send: marshal: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost,
		t.apiURL+"/sendMessage", bytes.NewReader(body))
	if err != nil {
		return "", fmt.Errorf("telegram_send: build request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := t.client.Do(req)
	if err != nil {
		return "", fmt.Errorf("telegram_send: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("telegram_send: HTTP %d", resp.StatusCode)
	}

	return fmt.Sprintf("message sent to chat %s", p.ChatID), nil
}
