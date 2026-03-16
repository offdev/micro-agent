package multiagent

import (
	"offdev/micro-agent-go/internal/core"
	"offdev/micro-agent-go/internal/tools"
)

// NewCodeAgent returns a sub-agent specialised for code generation, review, and testing.
// It has access to the filesystem tools and run_tests.
func NewCodeAgent(model core.ModelConfig) *core.Agent {
	return &core.Agent{
		ID: "code",
		Instructions: "You are an expert software engineer. You write correct, efficient, idiomatic code. " +
			"Read files before modifying them. Run tests after making changes. " +
			"Be precise: change only what is necessary, preserve existing structure unless explicitly asked to refactor.",
		Model: model,
		Tools: []core.Tool{
			tools.NewReadFile(),
			tools.NewWriteFile(),
			tools.NewAppendFile(),
			tools.NewEditFile(),
			tools.NewListDir(),
			tools.NewRunTests(),
		},
	}
}

// NewShellAgent returns a sub-agent specialised for shell command execution and system tasks.
// Shell execution is always enabled; the caller is responsible for sandboxing.
func NewShellAgent(model core.ModelConfig) *core.Agent {
	return &core.Agent{
		ID: "shell",
		Instructions: "You are a shell expert. Execute commands to accomplish system-level tasks. " +
			"Prefer targeted commands over broad ones. Always check command output before proceeding. " +
			"Never run destructive commands (rm -rf, drop table, etc.) without explicit confirmation in the task description.",
		Model: model,
		Tools: []core.Tool{
			tools.NewShellExec(true),
			tools.NewReadFile(),
			tools.NewListDir(),
		},
	}
}

// NewResearchAgent returns a sub-agent specialised for web research.
// browserlessURL is the base URL for the Browserless service (may be empty to disable).
func NewResearchAgent(model core.ModelConfig, browserlessURL string) *core.Agent {
	return &core.Agent{
		ID: "research",
		Instructions: "You are a research assistant. Use browser_search to find relevant sources, " +
			"then web_fetch or browser_content to read them in depth (browser_content for JavaScript-heavy or interactive sites). " +
			"Use browser_screenshot when a visual snapshot of a page is helpful. " +
			"Synthesise findings into concise, factual answers and always cite sources.",
		Model: model,
		Tools: []core.Tool{
			tools.NewBrowserSearch(browserlessURL),
			tools.NewWebFetch(),
			tools.NewBrowserContent(browserlessURL),
			tools.NewBrowserScreenshot(browserlessURL),
		},
	}
}

// NewWriteAgent returns a sub-agent specialised for long-form writing and editing.
func NewWriteAgent(model core.ModelConfig) *core.Agent {
	return &core.Agent{
		ID: "write",
		Instructions: "You are an expert writer and editor. Produce clear, well-structured prose. " +
			"Match the tone and style of existing content when editing. " +
			"Read the target file before writing or editing to understand context.",
		Model: model,
		Tools: []core.Tool{
			tools.NewReadFile(),
			tools.NewWriteFile(),
			tools.NewAppendFile(),
			tools.NewEditFile(),
		},
	}
}

// NewDataAgent returns a sub-agent specialised for data analysis and transformation.
// Shell execution is always enabled to allow scripting pipelines.
func NewDataAgent(model core.ModelConfig) *core.Agent {
	return &core.Agent{
		ID: "data",
		Instructions: "You are a data analysis expert. Process, transform, and analyse structured and " +
			"unstructured data. Use shell commands for heavy lifting (awk, jq, python, etc.). " +
			"Return findings as concise summaries with key numbers highlighted.",
		Model: model,
		Tools: []core.Tool{
			tools.NewReadFile(),
			tools.NewWriteFile(),
			tools.NewAppendFile(),
			tools.NewShellExec(true),
		},
	}
}
