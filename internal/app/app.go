// Package app runs the micro-agent application: wiring config, channels, supervisor,
// and the multi-channel message loop. cmd/ua invokes app.Run after loading config and setting up logging.
package app

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"offdev/micro-agent-go/internal/config"
	"offdev/micro-agent-go/internal/memory"
	"offdev/micro-agent-go/internal/provider/llamacpp"
)

// Run starts the application: applies workdir, builds supervisor and channels,
// then runs the multi-channel loop until ctx is cancelled.
// interactive and daemon select channel set; verbosity is passed to the supervisor logger.
// noFsIO and noWeb disable destructive fs tools and browser tools for the supervisor (and any sub-agents).
// noSpawn disables the spawn_agent tool entirely (no sub-agents).
func Run(
	ctx context.Context,
	cfg config.Config,
	interactive, daemon bool,
	verbosity int,
	noFsIO, noWeb, noSpawn bool,
	agentID string,
) error {
	if err := applyWorkdir(cfg.Workdir); err != nil {
		return fmt.Errorf("workdir: %w", err)
	}

	provider := llamacpp.New(cfg.LlamaURL)
	log := slog.Default()
	if verbosity >= 3 {
		provider.SetTraceLogger(log)
	}

	var embed memory.EmbedFunc
	if cfg.MemoryEmbed {
		embed = provider.Embed
	}
	memStore, err := memory.OpenStore(cfg, embed)
	if err != nil {
		slog.Warn("long-term memory unavailable", "err", err)
	}

	supervisor := buildSupervisor(cfg, provider, memStore, log, verbosity, noFsIO, noWeb, noSpawn, agentID)

	sessions := memory.NewSessionStore(cfg.MaxMessages)
	tree := memory.NewConversationTree()

	useCLI := interactive || (!daemon && isTerminal())
	channels, err := buildChannels(cfg, useCLI)
	if err != nil {
		return err
	}
	for _, ch := range channels {
		ch := ch
		defer ch.Close()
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

	return runMultiChannel(runCtx, cancel, cfg, channels, supervisor, sessions, tree)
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
