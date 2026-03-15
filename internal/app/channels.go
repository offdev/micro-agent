// Channel construction and heartbeat content for the app.
package app

import (
	"fmt"
	"os"
	"strings"

	"offdev/micro-agent-go/internal/channel"
	"offdev/micro-agent-go/internal/channel/cli"
	"offdev/micro-agent-go/internal/channel/cron"
	"offdev/micro-agent-go/internal/channel/telegram"
	"offdev/micro-agent-go/internal/config"
)

// buildChannels returns the set of channels to run based on config and useCLI.
// useCLI is true when interactive or when not daemon and stdin is a terminal.
func buildChannels(cfg config.Config, useCLI bool) ([]channel.Channel, error) {
	var channels []channel.Channel

	if useCLI {
		cliCh, err := cli.New("ua> ")
		if err != nil {
			return nil, fmt.Errorf("cli channel: %w", err)
		}
		channels = append(channels, cliCh)
	}

	if cfg.TelegramToken != "" {
		tgCh, err := telegram.New(cfg.TelegramToken)
		if err != nil {
			return nil, fmt.Errorf("telegram channel: %w", err)
		}
		channels = append(channels, tgCh)
	}

	if cfg.CronEnabled {
		content := loadHeartbeatContent(cfg.HeartbeatFile)
		cronCh, err := cron.New(cfg.MemoryDB, content, cfg.CronInterval)
		if err != nil {
			return nil, fmt.Errorf("cron channel: %w", err)
		}
		channels = append(channels, cronCh)
	}

	if len(channels) == 0 {
		return nil, fmt.Errorf("no channels configured; use --interactive or set CRON_ENABLED=true")
	}

	return channels, nil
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
