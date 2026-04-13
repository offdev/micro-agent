// Package telegram implements a Telegram Bot API long-polling channel.
// It receives updates via getUpdates long-polling and sends replies via the Bot API.
package telegram

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"offdev/micro-agent-go/internal/attachments"
	"offdev/micro-agent-go/internal/channel"
)

const (
	channelID      = "telegram"
	inboundBuf     = 64
	pollTimeout    = 30               // seconds; passed to Telegram's getUpdates timeout param
	httpTimeout    = 35 * time.Second // must exceed pollTimeout to avoid premature cancellation
	retryDelay     = 5 * time.Second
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

// Inbound file-bearing messages use Message.document (same file object family as InputMediaDocument when sending).
type tgDocument struct {
	FileID   string `json:"file_id"`
	FileName string `json:"file_name"`
	MimeType string `json:"mime_type"`
}

// tgPhotoSize is one variant in message.photo (largest last).
type tgPhotoSize struct {
	FileID string `json:"file_id"`
}

type message struct {
	Chat     chat          `json:"chat"`
	Text     string        `json:"text"`
	Caption  string        `json:"caption"`
	Document *tgDocument   `json:"document"`
	Photo    []tgPhotoSize `json:"photo"`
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
	apiURL   string
	msgs     chan *channel.InboundMessage
	client   *http.Client
	fileHTTP *http.Client // downloads (getFile); separate timeout from long-poll client
	cancel   context.CancelFunc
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
		apiURL:   APIBase + token,
		msgs:     make(chan *channel.InboundMessage, inboundBuf),
		client:   &http.Client{Timeout: httpTimeout},
		fileHTTP: &http.Client{Timeout: 3 * time.Minute},
		cancel:   cancel,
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

// fetchDocument resolves file_id via getFile and downloads bytes from Telegram's file server.
func (c *Channel) fetchDocument(ctx context.Context, fileID string) ([]byte, error) {
	getURL := c.apiURL + "/getFile?file_id=" + url.QueryEscape(fileID)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, getURL, nil)
	if err != nil {
		return nil, fmt.Errorf("telegram: getFile request: %w", err)
	}
	resp, err := c.fileHTTP.Do(req)
	if err != nil {
		return nil, fmt.Errorf("telegram: getFile: %w", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("telegram: getFile HTTP %d: %s", resp.StatusCode, string(bytes.TrimSpace(body)))
	}
	var gf struct {
		OK          bool   `json:"ok"`
		Description string `json:"description"`
		Result      struct {
			FilePath string `json:"file_path"`
		} `json:"result"`
	}
	if err := json.Unmarshal(body, &gf); err != nil {
		return nil, fmt.Errorf("telegram: getFile decode: %w", err)
	}
	if !gf.OK {
		if gf.Description != "" {
			return nil, fmt.Errorf("%s", gf.Description)
		}
		return nil, fmt.Errorf("getFile not ok")
	}
	path := gf.Result.FilePath
	if path == "" {
		return nil, fmt.Errorf("getFile: empty file_path")
	}
	token := strings.TrimPrefix(c.apiURL, APIBase)
	segs := strings.Split(path, "/")
	for i := range segs {
		segs[i] = url.PathEscape(segs[i])
	}
	fileURL := "https://api.telegram.org/file/bot" + token + "/" + strings.Join(segs, "/")
	req2, err := http.NewRequestWithContext(ctx, http.MethodGet, fileURL, nil)
	if err != nil {
		return nil, err
	}
	resp2, err := c.fileHTTP.Do(req2)
	if err != nil {
		return nil, fmt.Errorf("telegram: download file: %w", err)
	}
	defer resp2.Body.Close()
	if resp2.StatusCode != http.StatusOK {
		slurp, _ := io.ReadAll(resp2.Body)
		return nil, fmt.Errorf("telegram: file HTTP %d: %s", resp2.StatusCode, string(bytes.TrimSpace(slurp)))
	}
	return io.ReadAll(resp2.Body)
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
			if upd.Message == nil {
				continue
			}
			var contentParts []string
			if t := strings.TrimSpace(upd.Message.Text); t != "" {
				contentParts = append(contentParts, t)
			}
			if capt := strings.TrimSpace(upd.Message.Caption); capt != "" {
				contentParts = append(contentParts, capt)
			}
			content := strings.TrimSpace(strings.Join(contentParts, "\n"))

			var atts []channel.Attachment
			if doc := upd.Message.Document; doc != nil {
				data, err := c.fetchDocument(ctx, doc.FileID)
				if err != nil {
					select {
					case c.msgs <- &channel.InboundMessage{
						SessionID: strconv.FormatInt(upd.Message.Chat.ID, 10),
						Content:   "Could not download the attached document: " + err.Error(),
					}:
					default:
					}
					continue
				}
				fname := doc.FileName
				if fname == "" {
					fname = "document"
				}
				if im := attachments.ImageMIME(fname, doc.MimeType, data); im != "" {
					atts = append(atts, channel.Attachment{Filename: fname, MIME: im, Image: data})
				} else {
					extracted, err := attachments.ExtractText(fname, doc.MimeType, data)
					if err != nil {
						select {
						case c.msgs <- &channel.InboundMessage{
							SessionID: strconv.FormatInt(upd.Message.Chat.ID, 10),
							Content:   fmt.Sprintf("Could not read attached document %q: %v", fname, err),
						}:
						default:
						}
						continue
					}
					atts = append(atts, channel.Attachment{Filename: fname, MIME: doc.MimeType, Text: extracted})
				}
			}
			if photos := upd.Message.Photo; len(photos) > 0 {
				ph := photos[len(photos)-1]
				data, err := c.fetchDocument(ctx, ph.FileID)
				if err != nil {
					select {
					case c.msgs <- &channel.InboundMessage{
						SessionID: strconv.FormatInt(upd.Message.Chat.ID, 10),
						Content:   "Could not download the photo: " + err.Error(),
					}:
					default:
					}
					continue
				}
				mime := attachments.ImageMIME("photo.jpg", "image/jpeg", data)
				if mime == "" {
					mime = "image/jpeg"
				}
				atts = append(atts, channel.Attachment{Filename: "photo.jpg", MIME: mime, Image: data})
			}

			in := &channel.InboundMessage{
				SessionID:   strconv.FormatInt(upd.Message.Chat.ID, 10),
				Content:     content,
				Attachments: atts,
			}
			if !channel.InboundHasUserInput(in) {
				continue
			}
			select {
			case c.msgs <- in:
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
	mdReplaceBold    = regexp.MustCompile(`\*\*([\s\S]+?)\*\*`)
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

// postJSON POSTs JSON to c.apiURL+urlPath and returns an error including response body on non-2xx.
func (c *Channel) postJSON(ctx context.Context, urlPath string, payload any) error {
	body, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("telegram: marshal: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.apiURL+urlPath, bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("telegram: build request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.client.Do(req)
	if err != nil {
		return fmt.Errorf("telegram: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return c.httpError(resp, urlPath)
	}
	return nil
}

func (c *Channel) httpError(resp *http.Response, op string) error {
	body, _ := io.ReadAll(resp.Body)
	const maxBodyLen = 2048
	if len(body) > maxBodyLen {
		body = append(body[:maxBodyLen-3], '.', '.', '.')
	}
	if len(body) == 0 {
		return fmt.Errorf("telegram: %s HTTP %d", op, resp.StatusCode)
	}
	return fmt.Errorf("telegram: %s HTTP %d: %s", op, resp.StatusCode, string(body))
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
	return c.postJSON(ctx, "/sendMessage", payload)
}

// sendChatAction calls the Telegram Bot API sendChatAction endpoint (e.g. action "typing").
func (c *Channel) sendChatAction(ctx context.Context, chatID int64, action string) error {
	return c.postJSON(ctx, "/sendChatAction", map[string]interface{}{"chat_id": chatID, "action": action})
}
