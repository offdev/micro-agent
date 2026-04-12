// Multi-channel message loop: receive from channels, fan into a worker pool, process with supervisor.
package app

import (
	"context"
	"fmt"
	"sync"
	"time"

	"offdev/micro-agent-go/internal/channel"
	httpchannel "offdev/micro-agent-go/internal/channel/http"
	"offdev/micro-agent-go/internal/channel/telegram"
	"offdev/micro-agent-go/internal/config"
	"offdev/micro-agent-go/internal/core"
	"offdev/micro-agent-go/internal/memory"
	"offdev/micro-agent-go/internal/multiagent"
)

const (
	channelIDCLI      = "cli"
	channelIDHTTP     = "http"
	channelIDTelegram = "telegram"
	workerPoolSize    = 8
)

type inboundEnvelope struct {
	ch         channel.Channel
	msg        *channel.InboundMessage
	sessionKey string
}

// runMultiChannel fans messages from all channels into a fixed-size goroutine pool.
// Each channel runs its own receive goroutine. The CLI channel handles conversation forking inline.
// Context cancellation propagates into all goroutines for clean shutdown.
// Returns nil when context is cancelled and all receiver goroutines have exited.
func runMultiChannel(
	ctx context.Context,
	cancel context.CancelFunc,
	cfg config.Config,
	channels []channel.Channel,
	supervisor *multiagent.Supervisor,
	sessions *memory.SessionStore,
	tree *memory.ConversationTree,
) error {
	inbound := make(chan inboundEnvelope, workerPoolSize*2)
	router := &channel.SessionRouter{}

	var wg sync.WaitGroup
	for _, ch := range channels {
		ch := ch
		wg.Add(1)
		if ch.ID() == channelIDCLI {
			cliID := ch.ID()
			go runReceiver(ctx, cancel, ch, router, inbound, &wg, receiverOpts{
				getSessionKey: func(*channel.InboundMessage) string { return cliID },
				onRecvErr:     cancel,
			})
		} else {
			go runReceiver(ctx, cancel, ch, router, inbound, &wg, receiverOpts{
				getSessionKey: func(msg *channel.InboundMessage) string { return msg.SessionID },
			})
		}
	}

	go func() {
		wg.Wait()
		close(inbound)
	}()

	sem := make(chan struct{}, workerPoolSize)
	for env := range inbound {
		env := env
		sem <- struct{}{}
		go func() {
			defer func() { <-sem }()
			processMessage(ctx, cfg, env, supervisor, sessions, tree)
		}()
	}
	return nil
}

type receiverOpts struct {
	getSessionKey func(msg *channel.InboundMessage) string
	onRecvErr     func() // called on Receive error when ctx not cancelled (e.g. cancel for CLI)
}

func runReceiver(
	ctx context.Context,
	cancel context.CancelFunc,
	ch channel.Channel,
	router *channel.SessionRouter,
	inbound chan<- inboundEnvelope,
	wg *sync.WaitGroup,
	opts receiverOpts,
) {
	defer wg.Done()
	for {
		msg, err := ch.Receive(ctx)
		if err != nil {
			if opts.onRecvErr != nil && ctx.Err() == nil {
				opts.onRecvErr()
			}
			return
		}
		if channel.UserTextForModel(msg) == "" {
			continue
		}
		key := router.Key(ch.ID(), opts.getSessionKey(msg))
		select {
		case inbound <- inboundEnvelope{ch: ch, msg: msg, sessionKey: key}:
		case <-ctx.Done():
			return
		}
	}
}

func processMessage(
	ctx context.Context,
	cfg config.Config,
	env inboundEnvelope,
	supervisor *multiagent.Supervisor,
	sessions *memory.SessionStore,
	tree *memory.ConversationTree,
) {
	conv := sessions.GetOrCreate(env.sessionKey)

	if _, ok := tree.Get(env.sessionKey); !ok {
		tree.Add(&memory.ConversationNode{
			ID:        env.sessionKey,
			Conv:      conv,
			CreatedAt: time.Now(),
		})
	}

	conv.Append(core.Message{Role: core.RoleUser, Content: channel.UserTextForModel(env.msg)})

	var streamConsumer core.StreamConsumer
	if env.ch.ID() == channelIDTelegram {
		ctx = context.WithValue(ctx, telegram.SessionIDKey, env.msg.SessionID)
	} else if env.ch.ID() == channelIDHTTP {
		ctx = context.WithValue(ctx, httpchannel.SessionIDKey, env.msg.SessionID)
	}
	// Large buffer avoids deadlock: runStreamingTurn may enqueue many deltas before
	// StreamChunks drains; if StreamChunks blocks on stdout (Print/Sync), a small buffer
	// fills, streamConsumer blocks inside Run, chunkChan never closes, and CLI respDone
	// is never released (no prompt / no further input).
	chunkChan := make(chan channel.StreamChunk, 2048)
	defer close(chunkChan)
	go func() {
		_ = env.ch.StreamChunks(ctx, chunkChan)
	}()
	streamConsumer = func(d core.Delta) {
		if d.Content == "" && !d.Done && !d.Thinking {
			return
		}
		if d.Done {
			return
		}
		select {
		case chunkChan <- channel.StreamChunk{Content: d.Content, Thinking: d.Thinking}:
		case <-ctx.Done():
		}
	}

	result, err := supervisor.Run(ctx, conv, streamConsumer)
	if err != nil {
		if ctx.Err() != nil {
			return
		}
		_ = env.ch.Send(ctx, outboundMsg(env, fmt.Sprintf("error: %v", err)))
		return
	}

	if cfg.CompactionStrategy == "summarize" && estimateTokens(result.Messages) > cfg.CompactionThreshold {
		if compacted := runSummarizeCompaction(ctx, supervisor, result); compacted != nil {
			result = compacted
		}
	}

	sessions.Put(env.sessionKey, result)

	// On HTTP, streamed output is already visible, but Send must still finalize the request.
	if env.ch.ID() == channelIDHTTP {
		_ = env.ch.Send(ctx, outboundMsg(env, ""))
		return
	}

	// On CLI the reply was already displayed via StreamChunks; skip Send.
	if env.ch.ID() != channelIDCLI {
		if content := core.LastMessageContent(result.Messages, core.RoleAssistant); content != "" {
			_ = env.ch.Send(ctx, outboundMsg(env, content))
		}
	}
}

func outboundMsg(env inboundEnvelope, content string) *channel.OutboundMessage {
	return &channel.OutboundMessage{SessionID: env.msg.SessionID, Content: content}
}
