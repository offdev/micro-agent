// Package app runs the micro-agent application: wiring config, channels, supervisor,
// and the multi-channel message loop. cmd/ua invokes app.Run after loading config and setting up logging.
package app

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"strings"
	"sync"
	"syscall"
	"time"

	"offdev/micro-agent-go/internal/channel"
	"offdev/micro-agent-go/internal/channel/cli"
	"offdev/micro-agent-go/internal/channel/cron"
	"offdev/micro-agent-go/internal/channel/telegram"
	"offdev/micro-agent-go/internal/config"
	"offdev/micro-agent-go/internal/core"
	"offdev/micro-agent-go/internal/memory"
	"offdev/micro-agent-go/internal/multiagent"
	"offdev/micro-agent-go/internal/provider/llamacpp"
)

const (
	channelIDCLI   = "cli"
	workerPoolSize = 8
)

// Run starts the application: applies workdir, builds supervisor and channels,
// then runs the multi-channel loop until ctx is cancelled.
// interactive and daemon select channel set; verbosity is passed to the supervisor logger.
func Run(
	ctx context.Context,
	cfg config.Config,
	interactive, daemon bool,
	verbosity int,
) error {
	if err := applyWorkdir(cfg.Workdir); err != nil {
		return fmt.Errorf("workdir: %w", err)
	}

	provider := llamacpp.New(cfg.LlamaURL)
	log := slog.Default()
	if verbosity >= 3 {
		provider.SetTraceLogger(log)
	}

	memDB, err := memory.OpenStore(cfg.MemoryDB, provider.Embed)
	if err != nil {
		slog.Warn("long-term memory unavailable", "err", err)
	}

	supervisor := buildSupervisor(cfg, provider, memDB, log, verbosity)

	sessions := memory.NewSessionStore(0)
	tree := memory.NewConversationTree()
	var channels []channel.Channel

	useCLI := interactive || (!daemon && isTerminal())
	if useCLI {
		cliCh, err := cli.New("ua> ")
		if err != nil {
			return fmt.Errorf("cli channel: %w", err)
		}
		defer cliCh.Close()
		channels = append(channels, cliCh)
	}

	if cfg.TelegramToken != "" {
		tgCh, err := telegram.New(cfg.TelegramToken)
		if err != nil {
			return fmt.Errorf("telegram channel: %w", err)
		}
		defer tgCh.Close()
		channels = append(channels, tgCh)
	}

	if cfg.CronEnabled {
		content := loadHeartbeatContent(cfg.HeartbeatFile)
		cronCh, err := cron.New(cfg.MemoryDB, content, cfg.CronInterval)
		if err != nil {
			return fmt.Errorf("cron channel: %w", err)
		}
		defer cronCh.Close()
		channels = append(channels, cronCh)
	}

	if len(channels) == 0 {
		return fmt.Errorf("no channels configured; use --interactive, set TELEGRAM_BOT_TOKEN, or set CRON_ENABLED=true")
	}

	slog.Info("ua started",
		"model", cfg.Model,
		"provider", cfg.LlamaURL,
		"channels", len(channels),
		"daemon", daemon,
	)

	sigCtx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()
	runCtx, cancel := context.WithCancel(sigCtx)
	defer cancel()

	return runMultiChannel(runCtx, cancel, channels, supervisor, sessions, tree)
}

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
			processMessage(ctx, env, supervisor, sessions, tree)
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

	result, err := supervisor.Run(ctx, conv)
	if err != nil {
		if ctx.Err() != nil {
			return
		}
		_ = env.ch.Send(ctx, &channel.OutboundMessage{
			SessionID: env.msg.SessionID,
			Content:   fmt.Sprintf("error: %v", err),
		})
		return
	}

	sessions.Put(env.sessionKey, result)

	for i := len(result.Messages) - 1; i >= 0; i-- {
		if result.Messages[i].Role == core.RoleAssistant {
			_ = env.ch.Send(ctx, &channel.OutboundMessage{
				SessionID: env.msg.SessionID,
				Content:   result.Messages[i].Content,
			})
			break
		}
	}
}

func applyWorkdir(dir string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("mkdir %s: %w", dir, err)
	}
	return os.Chdir(dir)
}

func isTerminal() bool {
	fi, err := os.Stdin.Stat()
	if err != nil {
		return false
	}
	return fi.Mode()&os.ModeCharDevice != 0
}

func loadHeartbeatContent(path string) string {
	if path == "" {
		path = "HEARTBEAT.md"
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return "HEARTBEAT: periodic agent tick. Review current goals and continue autonomous work."
	}
	return strings.TrimSpace(string(data))
}
