// Multi-channel message loop: receive from channels, fan into a worker pool, process with supervisor.
package app

import (
	"context"
	"fmt"
	"sync"
	"time"

	"offdev/micro-agent-go/internal/channel"
	"offdev/micro-agent-go/internal/channel/telegram"
	"offdev/micro-agent-go/internal/config"
	"offdev/micro-agent-go/internal/core"
	"offdev/micro-agent-go/internal/memory"
	"offdev/micro-agent-go/internal/multiagent"
)

const (
	channelIDCLI      = "cli"
	channelIDTelegram = "telegram"
	workerPoolSize    = 8
)

type inboundEnvelope struct {
	ch         channel.Channel
	msg        *channel.InboundMessage
	sessionKey string
}

// runMultiChannel fans messages from all channels into a fixed-size goroutine pool.
// Each channel runs its own receive goroutine. The CLI channel handles /fork inline.
// Context cancellation propagates into all goroutines for clean shutdown.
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
			go runCLIReceiver(ctx, cancel, ch, router, sessions, tree, inbound, &wg)
		} else {
			go runReceiver(ctx, ch, router, inbound, &wg)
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

func runCLIReceiver(
	ctx context.Context,
	cancel context.CancelFunc,
	ch channel.Channel,
	router *channel.SessionRouter,
	sessions *memory.SessionStore,
	tree *memory.ConversationTree,
	inbound chan<- inboundEnvelope,
	wg *sync.WaitGroup,
) {
	defer wg.Done()
	currentSessionID := ch.ID()

	for {
		msg, err := ch.Receive(ctx)
		if err != nil {
			if ctx.Err() == nil {
				cancel()
			}
			return
		}

		if msg.Content == "" {
			continue
		}

		key := router.Key(ch.ID(), currentSessionID)
		select {
		case inbound <- inboundEnvelope{ch: ch, msg: msg, sessionKey: key}:
		case <-ctx.Done():
			return
		}
	}
}

func runReceiver(
	ctx context.Context,
	ch channel.Channel,
	router *channel.SessionRouter,
	inbound chan<- inboundEnvelope,
	wg *sync.WaitGroup,
) {
	defer wg.Done()

	for {
		msg, err := ch.Receive(ctx)
		if err != nil {
			return
		}
		if msg.Content == "" {
			continue
		}
		key := router.Key(ch.ID(), msg.SessionID)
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

	conv.Append(core.Message{Role: core.RoleUser, Content: env.msg.Content})

	var streamConsumer core.StreamConsumer
	if env.ch.ID() == channelIDTelegram {
		ctx = context.WithValue(ctx, telegram.SessionIDKey, env.msg.SessionID)
	}
	chunkChan := make(chan channel.StreamChunk, 32)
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

	// On CLI the reply was already displayed via StreamChunks; skip Send. Other channels need Send.
	if env.ch.ID() != channelIDCLI {
		for i := len(result.Messages) - 1; i >= 0; i-- {
			if result.Messages[i].Role == core.RoleAssistant {
				_ = env.ch.Send(ctx, outboundMsg(env, result.Messages[i].Content))
				break
			}
		}
	}
}

func outboundMsg(env inboundEnvelope, content string) *channel.OutboundMessage {
	return &channel.OutboundMessage{SessionID: env.msg.SessionID, Content: content}
}
