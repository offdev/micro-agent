// Package telegram implements a Telegram Bot API long-polling channel.
// It receives updates via getUpdates long-polling and sends replies via the Bot API.
package telegram

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"offdev/micro-agent-go/internal/channel"
)

const (
	channelID   = "telegram"
	maxMsgLen   = 4096
	inboundBuf  = 64
	apiBase     = "https://api.telegram.org/bot"
	pollTimeout = 30               // seconds; passed to Telegram's getUpdates timeout param
	httpTimeout = 35 * time.Second // must exceed pollTimeout to avoid premature cancellation
	retryDelay  = 5 * time.Second
)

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
	ChatID int64  `json:"chat_id"`
	Text   string `json:"text"`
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
		apiURL: apiBase + token,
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
// Content is truncated to maxMsgLen Unicode code points if necessary.
func (c *Channel) Send(ctx context.Context, msg *channel.OutboundMessage) error {
	chatID, err := strconv.ParseInt(msg.SessionID, 10, 64)
	if err != nil {
		return fmt.Errorf("telegram: invalid session ID %q: %w", msg.SessionID, err)
	}

	text := msg.Content
	if runes := []rune(text); len(runes) > maxMsgLen {
		text = string(runes[:maxMsgLen-1]) + "…"
	}

	return c.sendMessage(ctx, chatID, text)
}

// Stream drains chunks and discards them; streaming edits are a future feature.
func (c *Channel) Stream(_ context.Context, chunks <-chan string) error {
	for range chunks {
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

// sendMessage calls the Telegram Bot API sendMessage endpoint.
func (c *Channel) sendMessage(ctx context.Context, chatID int64, text string) error {
	body, err := json.Marshal(sendMsgReq{ChatID: chatID, Text: text})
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
