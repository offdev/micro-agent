// Context compaction: summarize older messages to stay within token limits.
package app

import (
	"context"

	"offdev/micro-agent-go/internal/core"
	"offdev/micro-agent-go/internal/multiagent"
)

const compactionRecentN = 10

func estimateTokens(msgs []core.Message) int {
	n := 0
	for i := range msgs {
		n += len(msgs[i].Content) / 4
	}
	return n
}

func runSummarizeCompaction(ctx context.Context, supervisor *multiagent.Supervisor, result *core.Conversation) *core.Conversation {
	msgs := result.Messages
	if len(msgs) <= 1+compactionRecentN {
		return nil
	}
	start := 1
	end := len(msgs) - compactionRecentN
	toSummarize := msgs[start:end]
	synthetic := make([]core.Message, 0, len(toSummarize)+2)
	if msgs[0].Role == core.RoleSystem {
		synthetic = append(synthetic, msgs[0])
	}
	synthetic = append(synthetic, toSummarize...)
	synthetic = append(synthetic, core.Message{Role: core.RoleUser, Content: "Summarize the above conversation concisely in a few sentences."})
	syntheticConv := &core.Conversation{ID: result.ID, Messages: synthetic}
	out, err := supervisor.Run(ctx, syntheticConv, nil)
	if err != nil {
		return nil
	}
	var summaryContent string
	for i := len(out.Messages) - 1; i >= 0; i-- {
		if out.Messages[i].Role == core.RoleAssistant && out.Messages[i].Content != "" {
			summaryContent = out.Messages[i].Content
			break
		}
	}
	if summaryContent == "" {
		return nil
	}
	trimmed := make([]core.Message, 0, 1+1+compactionRecentN)
	if msgs[0].Role == core.RoleSystem {
		trimmed = append(trimmed, msgs[0])
	}
	trimmed = append(trimmed, core.Message{Role: core.RoleAssistant, Content: summaryContent})
	trimmed = append(trimmed, msgs[len(msgs)-compactionRecentN:]...)
	return &core.Conversation{ID: result.ID, Messages: trimmed}
}
