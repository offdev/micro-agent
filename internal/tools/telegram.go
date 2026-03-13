package tools

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"offdev/micro-agent-go/internal/channel/telegram"
	"offdev/micro-agent-go/internal/core"
)

const telegramSendTimeout = 10 * time.Second
const telegramCaptionLimit = 1024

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

type telegramSendPhotoReq struct {
	ChatID    int64  `json:"chat_id"`
	Photo     string `json:"photo"`
	Caption   string `json:"caption,omitempty"`
	ParseMode string `json:"parse_mode,omitempty"`
}

type telegramSendDocumentReq struct {
	ChatID    int64  `json:"chat_id"`
	Document  string `json:"document"`
	Caption   string `json:"caption,omitempty"`
	ParseMode string `json:"parse_mode,omitempty"`
}

// NewTelegramSend returns a tool that sends messages via the Telegram Bot API.
// token is the bot token (TELEGRAM_BOT_TOKEN).
// defaultChatID, when non-zero, is used when the caller omits chat_id.
func NewTelegramSend(token string, defaultChatID int64) core.Tool {
	return &telegramSendTool{
		apiURL:        telegram.APIBase + token,
		client:        &http.Client{Timeout: telegramSendTimeout},
		defaultChatID: defaultChatID,
	}
}

func (t *telegramSendTool) Name() string { return "telegram_send" }

func (t *telegramSendTool) Description() string {
	if t.defaultChatID != 0 {
		return fmt.Sprintf("Send a Telegram message to a chat. chat_id defaults to %d when omitted. Format (HTML/Markdown/plain) is chosen automatically from the message content.", t.defaultChatID)
	}
	return "Send a Telegram message to a chat. Requires the chat_id (numeric, as a string) and the message text. Format (HTML/Markdown/plain) is chosen automatically from the message content."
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
					"description": "Message text to send. Used as the message body or as the caption when sending an attachment. Truncated to Telegram limits if longer."
				},
				"photo_url": {
					"type": "string",
					"description": "Optional HTTPS URL of an image to send as a photo. When set, the tool calls sendPhoto with this URL and uses text as the caption."
				},
				"photo_path": {
					"type": "string",
					"description": "Optional local filesystem path of an image to upload as a photo. When set (and photo_url is empty), the tool uploads the file via multipart/form-data and uses text as the caption."
				},
				"document_url": {
					"type": "string",
					"description": "Optional HTTPS URL of a file to send as a document. When set (and photo_url/photo_path are empty), the tool calls sendDocument with this URL and uses text as the caption."
				},
				"document_path": {
					"type": "string",
					"description": "Optional local filesystem path of a file to upload as a document. When set (and photo_* and document_url are empty), the tool uploads the file via multipart/form-data and uses text as the caption."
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
				"description": "Message text to send. Used as the message body or as the caption when sending an attachment. Truncated to Telegram limits if longer."
			},
			"photo_url": {
				"type": "string",
				"description": "Optional HTTPS URL of an image to send as a photo. When set, the tool calls sendPhoto with this URL and uses text as the caption."
			},
			"photo_path": {
				"type": "string",
				"description": "Optional local filesystem path of an image to upload as a photo. When set (and photo_url is empty), the tool uploads the file via multipart/form-data and uses text as the caption."
			},
			"document_url": {
				"type": "string",
				"description": "Optional HTTPS URL of a file to send as a document. When set (and photo_* are empty), the tool calls sendDocument with this URL and uses text as the caption."
			},
			"document_path": {
				"type": "string",
				"description": "Optional local filesystem path of a file to upload as a document. When set (and photo_* and document_url are empty), the tool uploads the file via multipart/form-data and uses text as the caption."
			}
		},
		"required": ["chat_id", "text"]
	}`)
}

func (t *telegramSendTool) Execute(ctx context.Context, params json.RawMessage) (string, error) {
	var p struct {
		ChatID       string `json:"chat_id"`
		Text         string `json:"text"`
		PhotoURL     string `json:"photo_url"`
		PhotoPath    string `json:"photo_path"`
		DocumentURL  string `json:"document_url"`
		DocumentPath string `json:"document_path"`
	}
	if err := json.Unmarshal(params, &p); err != nil {
		return "", fmt.Errorf("telegram_send: invalid params: %w", err)
	}
	if p.Text == "" {
		return "", fmt.Errorf("telegram_send: text is required")
	}

	if p.PhotoURL != "" && p.PhotoPath != "" {
		return "", fmt.Errorf("telegram_send: only one of photo_url or photo_path may be set")
	}
	if p.DocumentURL != "" && p.DocumentPath != "" {
		return "", fmt.Errorf("telegram_send: only one of document_url or document_path may be set")
	}
	if (p.PhotoURL != "" || p.PhotoPath != "") && (p.DocumentURL != "" || p.DocumentPath != "") {
		return "", fmt.Errorf("telegram_send: only one of photo_* or document_* may be set")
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

	// Decide between plain message, photo, or document.
	if p.PhotoURL == "" && p.PhotoPath == "" && p.DocumentURL == "" && p.DocumentPath == "" {
		text, parseMode, _ := telegram.PrepareContent(p.Text, "")
		if err := t.postJSON(ctx, "/sendMessage", telegramSendReq{
			ChatID:    chatID,
			Text:      text,
			ParseMode: parseMode,
		}); err != nil {
			return "", err
		}
	} else {
		caption, parseMode, _ := telegram.PrepareContent(p.Text, "")
		if runes := []rune(caption); len(runes) > telegramCaptionLimit {
			caption = string(runes[:telegramCaptionLimit-1]) + "…"
		}

		switch {
		case p.PhotoPath != "":
			fields := map[string]string{
				"chat_id": strconv.FormatInt(chatID, 10),
			}
			if caption != "" {
				fields["caption"] = caption
			}
			if parseMode != "" {
				fields["parse_mode"] = parseMode
			}
			if err := t.postMultipart(ctx, "/sendPhoto", fields, "photo", p.PhotoPath); err != nil {
				return "", err
			}
		case p.DocumentPath != "":
			fields := map[string]string{
				"chat_id": strconv.FormatInt(chatID, 10),
			}
			if caption != "" {
				fields["caption"] = caption
			}
			if parseMode != "" {
				fields["parse_mode"] = parseMode
			}
			if err := t.postMultipart(ctx, "/sendDocument", fields, "document", p.DocumentPath); err != nil {
				return "", err
			}
		case p.PhotoURL != "":
			if err := t.postJSON(ctx, "/sendPhoto", telegramSendPhotoReq{
				ChatID:    chatID,
				Photo:     p.PhotoURL,
				Caption:   caption,
				ParseMode: parseMode,
			}); err != nil {
				return "", err
			}
		case p.DocumentURL != "":
			if err := t.postJSON(ctx, "/sendDocument", telegramSendDocumentReq{
				ChatID:    chatID,
				Document:  p.DocumentURL,
				Caption:   caption,
				ParseMode: parseMode,
			}); err != nil {
				return "", err
			}
		default:
			return "", fmt.Errorf("telegram_send: unsupported attachment combination")
		}
	}

	return fmt.Sprintf("message sent to chat %s", p.ChatID), nil
}

func (t *telegramSendTool) postJSON(ctx context.Context, endpoint string, payload any) error {
	body, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("telegram_send: marshal: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost,
		t.apiURL+endpoint, bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("telegram_send: build request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := t.client.Do(req)
	if err != nil {
		return fmt.Errorf("telegram_send: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, readErr := io.ReadAll(resp.Body)
		if readErr != nil {
			return fmt.Errorf("telegram_send: HTTP %d (failed to read body: %v)", resp.StatusCode, readErr)
		}

		const maxBodyLen = 2048
		if len(body) > maxBodyLen {
			body = append(body[:maxBodyLen-3], '.', '.', '.')
		}

		return fmt.Errorf("telegram_send: HTTP %d: %s", resp.StatusCode, string(body))
	}
	return nil
}

func (t *telegramSendTool) postMultipart(ctx context.Context, endpoint string, fields map[string]string, fileField, filePath string) error {
	f, err := os.Open(filePath)
	if err != nil {
		return fmt.Errorf("telegram_send: open file %q: %w", filePath, err)
	}
	defer f.Close()

	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)

	for k, v := range fields {
		if err := w.WriteField(k, v); err != nil {
			return fmt.Errorf("telegram_send: write field %q: %w", k, err)
		}
	}

	part, err := w.CreateFormFile(fileField, filepath.Base(filePath))
	if err != nil {
		return fmt.Errorf("telegram_send: create form file: %w", err)
	}
	if _, err := io.Copy(part, f); err != nil {
		return fmt.Errorf("telegram_send: copy file: %w", err)
	}

	if err := w.Close(); err != nil {
		return fmt.Errorf("telegram_send: close multipart writer: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost,
		t.apiURL+endpoint, &buf)
	if err != nil {
		return fmt.Errorf("telegram_send: build request: %w", err)
	}
	req.Header.Set("Content-Type", w.FormDataContentType())

	resp, err := t.client.Do(req)
	if err != nil {
		return fmt.Errorf("telegram_send: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, readErr := io.ReadAll(resp.Body)
		if readErr != nil {
			return fmt.Errorf("telegram_send: HTTP %d (failed to read body: %v)", resp.StatusCode, readErr)
		}

		const maxBodyLen = 2048
		if len(body) > maxBodyLen {
			body = append(body[:maxBodyLen-3], '.', '.', '.')
		}

		return fmt.Errorf("telegram_send: HTTP %d: %s", resp.StatusCode, string(body))
	}
	return nil
}
