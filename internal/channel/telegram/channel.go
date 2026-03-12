// Package telegram implements a Telegram Bot API long-polling channel.
// It receives updates via getUpdates long-polling and sends replies via the Bot API.
package telegram

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"offdev/micro-agent-go/internal/channel"
)

const (
	channelID   = "telegram"
	inboundBuf   = 64
	pollTimeout  = 30               // seconds; passed to Telegram's getUpdates timeout param
	httpTimeout  = 35 * time.Second // must exceed pollTimeout to avoid premature cancellation
	retryDelay   = 5 * time.Second
	typingInterval = 4 * time.Second // max frequency for "typing" chat actions
)

// APIBase is the Telegram Bot API base URL without the token. Used by the channel and telegram_send tool.
const APIBase = "https://api.telegram.org/bot"

// MaxMessageLength is Telegram's sendMessage text limit (Unicode code points). Content longer than this is truncated.
const MaxMessageLength = 4096

// contextKey type for context values (private to package).
type contextKey string

// SessionIDKey is the context key for passing session ID into StreamChunks (for typing actions).
const SessionIDKey contextKey = "session_id"

// update is the minimal Telegram Bot API Update payload needed for text messages.
type update struct {
	UpdateID int64    `json:"update_id"`
	Message  *message `json:"message"`
}

type message struct {
	Chat chat   `json:"chat"`
	Text string `json:"text"`
}

type chat struct {
	ID int64 `json:"id"`
}

type sendMsgReq struct {
	ChatID    int64  `json:"chat_id"`
	Text      string `json:"text"`
	ParseMode string `json:"parse_mode,omitempty"`
}

type getUpdatesResp struct {
	OK     bool     `json:"ok"`
	Result []update `json:"result"`
}

// Channel is a Telegram Bot API long-polling channel.
// It polls getUpdates in a background goroutine and delivers replies via the Bot API.
// Safe for concurrent use.
type Channel struct {
	apiURL string
	msgs   chan *channel.InboundMessage
	client *http.Client
	cancel context.CancelFunc
}

// New creates a Telegram long-polling Channel and starts the polling goroutine.
// token is the bot token (TELEGRAM_BOT_TOKEN).
// Returns an error if token is empty.
func New(token string) (*Channel, error) {
	if token == "" {
		return nil, fmt.Errorf("telegram: TELEGRAM_BOT_TOKEN required")
	}
	ctx, cancel := context.WithCancel(context.Background())
	ch := &Channel{
		apiURL: APIBase + token,
		msgs:   make(chan *channel.InboundMessage, inboundBuf),
		client: &http.Client{Timeout: httpTimeout},
		cancel: cancel,
	}
	go ch.poll(ctx)
	return ch, nil
}

// ID returns the fixed channel identifier.
func (c *Channel) ID() string { return channelID }

// Receive blocks until an inbound update arrives or ctx is cancelled.
func (c *Channel) Receive(ctx context.Context) (*channel.InboundMessage, error) {
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case msg := <-c.msgs:
		return msg, nil
	}
}

// Send delivers msg.Content to the Telegram chat identified by msg.SessionID.
// Content is truncated and parse_mode is chosen or applied via PrepareContent.
func (c *Channel) Send(ctx context.Context, msg *channel.OutboundMessage) error {
	chatID, err := strconv.ParseInt(msg.SessionID, 10, 64)
	if err != nil {
		return fmt.Errorf("telegram: invalid session ID %q: %w", msg.SessionID, err)
	}
	text, parseMode, skipEscape := PrepareContent(msg.Content, msg.ParseMode)
	return c.sendMessage(ctx, chatID, text, parseMode, skipEscape)
}

// PrepareContent truncates text to MaxMessageLength, chooses or applies parse_mode, and converts
// unsupported Markdown (** and ##) to HTML when needed. Call from the channel Send or telegram_send tool.
// existingParseMode is used when non-empty; otherwise parse mode is chosen from content.
// Returns prepared text, final parse_mode, and skipEscape (true when text was already escaped by MarkdownToHTML).
func PrepareContent(text string, existingParseMode string) (preparedText string, parseMode string, skipEscape bool) {
	if runes := []rune(text); len(runes) > MaxMessageLength {
		text = string(runes[:MaxMessageLength-1]) + "…"
	}
	if existingParseMode != "" {
		parseMode = existingParseMode
	} else {
		parseMode = ChooseParseMode(text)
	}
	if parseMode == "Markdown" && HasUnsupportedMarkdown(text) {
		text = MarkdownToHTML(text)
		parseMode = "HTML"
		skipEscape = true
	}
	return text, parseMode, skipEscape
}

// SendTyping sends the "typing" chat action to the given chat so the user sees a typing indicator.
// sessionID is the Telegram chat ID as a string (same as OutboundMessage.SessionID).
func (c *Channel) SendTyping(ctx context.Context, sessionID string) error {
	chatID, err := strconv.ParseInt(sessionID, 10, 64)
	if err != nil {
		return fmt.Errorf("telegram: invalid session ID %q: %w", sessionID, err)
	}
	return c.sendChatAction(ctx, chatID, "typing")
}

// StreamChunks drains the chunks channel and sends "typing" chat actions at most once every
// typingInterval while streaming (reasoning or replying). Session ID must be set on ctx via
// context.WithValue(ctx, telegram.SessionIDKey, sessionID). SendTyping is invoked in a goroutine
// so the chunk loop never blocks on network I/O.
func (c *Channel) StreamChunks(ctx context.Context, chunks <-chan channel.StreamChunk) error {
	sessionID, _ := ctx.Value(SessionIDKey).(string)
	if sessionID != "" {
		go c.SendTyping(ctx, sessionID)
	}
	ticker := time.NewTicker(typingInterval)
	defer ticker.Stop()

	var thinking bool
	inStream := true // we're streaming as soon as we're waiting on chunks
	var mu sync.Mutex
	go func() {
		for range ticker.C {
			mu.Lock()
			t, active := thinking, inStream
			mu.Unlock()
			if sessionID != "" && (t || active) {
				go c.SendTyping(ctx, sessionID)
			}
		}
	}()

	for ch := range chunks {
		mu.Lock()
		wasThinking := thinking
		thinking = ch.Thinking
		mu.Unlock()
		if ch.Thinking && !wasThinking && sessionID != "" {
			go c.SendTyping(ctx, sessionID)
		}
	}
	return nil
}

// Close cancels the polling goroutine. Outstanding Receive calls unblock via ctx cancellation.
func (c *Channel) Close() error {
	c.cancel()
	return nil
}

// poll runs the getUpdates long-polling loop until ctx is cancelled.
// On transient errors it waits retryDelay before retrying.
func (c *Channel) poll(ctx context.Context) {
	var offset int64
	for {
		updates, err := c.getUpdates(ctx, offset)
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(retryDelay):
			}
			continue
		}

		for i := range updates {
			upd := &updates[i]
			if upd.UpdateID >= offset {
				offset = upd.UpdateID + 1
			}
			if upd.Message == nil || strings.TrimSpace(upd.Message.Text) == "" {
				continue
			}
			select {
			case c.msgs <- &channel.InboundMessage{
				SessionID: strconv.FormatInt(upd.Message.Chat.ID, 10),
				Content:   upd.Message.Text,
			}:
			default:
				// Buffer full: drop update rather than blocking the poll loop.
			}
		}
	}
}

// getUpdates calls the Telegram Bot API getUpdates with long polling.
// offset marks the next unseen update ID; timeout is the server-side long-poll wait in seconds.
func (c *Channel) getUpdates(ctx context.Context, offset int64) ([]update, error) {
	url := fmt.Sprintf("%s/getUpdates?offset=%d&timeout=%d&allowed_updates=message",
		c.apiURL, offset, pollTimeout)

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, fmt.Errorf("telegram: build getUpdates request: %w", err)
	}

	resp, err := c.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("telegram: getUpdates: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("telegram: getUpdates HTTP %d", resp.StatusCode)
	}

	var result getUpdatesResp
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return nil, fmt.Errorf("telegram: decode getUpdates: %w", err)
	}
	if !result.OK {
		return nil, fmt.Errorf("telegram: getUpdates not ok")
	}
	return result.Result, nil
}

// htmlTag matches opening or closing tags supported by Telegram HTML parse_mode
// (b, strong, i, em, u, ins, s, strike, del, code, pre, a, span, tg-spoiler, blockquote).
// Whitelisting avoids false positives from URLs (<https://...>) or math (<, >).
var htmlTag = regexp.MustCompile(`</?(?:b|strong|i|em|u|ins|s|strike|del|code|pre|a|span|tg-spoiler|blockquote)(?:\s[^>]*)?>`)

// markdownPatterns detect unambiguous Telegram legacy Markdown (*bold*, _italic_, `code`, [text](url)),
// plus **bold** and ATX headings (##) which Telegram legacy Markdown does not support (we convert those to HTML).
var (
	// Inline code: at least one non-backtick between backticks (avoids "`" alone).
	mdInlineCode = regexp.MustCompile("`[^`\n]+`")
	// Fenced code block opening (strong signal).
	mdFencedBlock = regexp.MustCompile("```[^`]*")
	// Bold: **content** (non-empty; [\s\S]+? allows newlines) or __content__ (at least one non-underscore).
	mdBoldDouble = regexp.MustCompile(`\*\*[\s\S]+?\*\*`)
	mdBoldUnder  = regexp.MustCompile(`__[^_\s][^_]*__`)
	// ATX heading: line (or start) with 1–6 # then space and content.
	mdHeading = regexp.MustCompile(`(?:^|\n)#{1,6}\s+[^\n]+`)
	// Link: [label](url) — requires both brackets and parens.
	mdLink = regexp.MustCompile(`\[[^\]]+\]\([^)]+\)`)
	// Used by markdownToHTML (compiled once).
	mdReplaceBold   = regexp.MustCompile(`\*\*([\s\S]+?)\*\*`)
	mdReplaceHeading = regexp.MustCompile(`(^|\n)(#{1,6})\s+([^\n]*)`)
)

// ChooseParseMode picks parse_mode from message content: HTML if known Telegram tags
// are present (then text is escaped for HTML); else "Markdown" if unambiguous markdown
// patterns are present (legacy mode, sent as-is). ** and ## are detected but Telegram
// legacy Markdown does not support them; when present we convert to HTML in Send.
// MarkdownV2 is not auto-chosen because it requires escaping many characters.
func ChooseParseMode(text string) string {
	if strings.TrimSpace(text) == "" {
		return ""
	}
	if htmlTag.MatchString(text) {
		return "HTML"
	}
	if mdInlineCode.MatchString(text) || mdFencedBlock.MatchString(text) ||
		mdBoldDouble.MatchString(text) || mdBoldUnder.MatchString(text) ||
		mdHeading.MatchString(text) || mdLink.MatchString(text) {
		return "Markdown"
	}
	return ""
}

// HasUnsupportedMarkdown reports whether text contains ** or ATX headings (##).
// Telegram legacy Markdown uses single * for bold and does not support headings;
// callers should convert to HTML so they render correctly.
func HasUnsupportedMarkdown(text string) bool {
	return mdBoldDouble.MatchString(text) || mdHeading.MatchString(text)
}

// MarkdownToHTML converts ** and ATX headings to Telegram HTML, and escapes the rest.
// Call when HasUnsupportedMarkdown(text) and parse_mode would be Markdown.
// Result is safe to send with parse_mode "HTML" and must not be escaped again.
func MarkdownToHTML(text string) string {
	escaped := escapeHTML(text)
	escaped = mdReplaceBold.ReplaceAllString(escaped, "<b>$1</b>")
	escaped = mdReplaceHeading.ReplaceAllString(escaped, "$1<b>$3</b>")
	return escaped
}

// escapeHTML replaces &, <, > so that plain text is safe for Telegram parse_mode HTML.
func escapeHTML(s string) string {
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;").Replace(s)
}

// sendMessage calls the Telegram Bot API sendMessage endpoint.
// When parseMode is "HTML" and !skipEscape, text is escaped so literal <, >, & do not break parsing.
// skipEscape is true when text was already converted and escaped by markdownToHTML.
func (c *Channel) sendMessage(ctx context.Context, chatID int64, text, parseMode string, skipEscape bool) error {
	if parseMode == "HTML" && !skipEscape {
		text = escapeHTML(text)
	}
	payload := sendMsgReq{ChatID: chatID, Text: text}
	if parseMode != "" {
		payload.ParseMode = parseMode
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("telegram: marshal send: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost,
		c.apiURL+"/sendMessage", bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("telegram: build sendMessage request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.client.Do(req)
	if err != nil {
		return fmt.Errorf("telegram: sendMessage: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("telegram: sendMessage HTTP %d", resp.StatusCode)
	}
	return nil
}

// sendChatAction calls the Telegram Bot API sendChatAction endpoint (e.g. action "typing").
func (c *Channel) sendChatAction(ctx context.Context, chatID int64, action string) error {
	body, err := json.Marshal(map[string]interface{}{"chat_id": chatID, "action": action})
	if err != nil {
		return fmt.Errorf("telegram: marshal sendChatAction: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost,
		c.apiURL+"/sendChatAction", bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("telegram: build sendChatAction request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.client.Do(req)
	if err != nil {
		return fmt.Errorf("telegram: sendChatAction: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("telegram: sendChatAction HTTP %d", resp.StatusCode)
	}
	return nil
}
