package telegram

import "testing"

func TestChooseParseMode(t *testing.T) {
	tests := []struct {
		name string
		text string
		want string
	}{
		{"empty", "", ""},
		{"space only", "  \n  ", ""},
		{"HTML tag", "use <b>bold</b> here", "HTML"},
		{"double asterisk bold", "Hello **world**", "Markdown"},
		{"bold with newline", "**line1\nline2**", "Markdown"},
		{"ATX heading", "## Heading", "Markdown"},
		{"ATX at start", "# One\nbody", "Markdown"},
		{"inline code", "use `code`", "Markdown"},
		{"link", "see [here](https://x.com)", "Markdown"},
		{"plain", "just plain text", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := ChooseParseMode(tt.text); got != tt.want {
				t.Errorf("ChooseParseMode() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestHasUnsupportedMarkdown(t *testing.T) {
	tests := []struct {
		text string
		want bool
	}{
		{"**bold**", true},
		{"## Heading", true},
		{"**a** and ## B", true},
		{"*single* and `code`", false},
		{"plain", false},
	}
	for _, tt := range tests {
		if got := HasUnsupportedMarkdown(tt.text); got != tt.want {
			t.Errorf("HasUnsupportedMarkdown(%q) = %v, want %v", tt.text, got, tt.want)
		}
	}
}

func TestMarkdownToHTML(t *testing.T) {
	tests := []struct {
		name string
		text string
		want string
	}{
		{"bold", "**hello**", "<b>hello</b>"},
		{"heading", "## Title", "<b>Title</b>"},
		{"escape", "1 < 2 & 3", "1 &lt; 2 &amp; 3"},
		{"bold then heading", "**x**\n## Y", "<b>x</b>\n<b>Y</b>"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := MarkdownToHTML(tt.text); got != tt.want {
				t.Errorf("MarkdownToHTML() = %q, want %q", got, tt.want)
			}
		})
	}
}
