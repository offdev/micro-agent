package txtract

import (
	"fmt"
	"strings"
	"unicode"

	"golang.org/x/net/html"
)

// NodeToMarkdown converts an HTML DOM subtree rooted at n into GitHub-flavoured
// Markdown. The input tree is not mutated. Callers are expected to run
// PruneDOM and FlattenDOM beforehand when they want readability-style content
// and a simplified structure, but this function is robust to raw DOM input.
//
// The implementation is intentionally self-contained and does not rely on any
// external markdown libraries; it is inspired by Johannes Kaufmann's
// html-to-markdown project but uses only the Go standard library and
// golang.org/x/net/html.
func NodeToMarkdown(n *html.Node) (string, error) {
	if n == nil {
		return "", nil
	}
	clone := cloneNode(n)
	if clone == nil {
		return "", nil
	}

	clone = PruneDOM(clone)
	clone = FlattenDOM(clone)
	clone = ExtractMainContent(clone)
	if clone == nil {
		return "", fmt.Errorf("no main content extracted")
	}

	w := &mdWriter{}
	w.render(clone, blockContextRoot)
	w.trimTrailingSpaces()
	out := strings.TrimSpace(w.buf.String())
	if out == "" {
		return "", nil
	}
	out += "\n"
	return out, nil
}

type blockContext int

const (
	blockContextRoot blockContext = iota
	blockContextParagraph
	blockContextBlock
	blockContextListItem
	blockContextCodeBlock
	blockContextTableCell
)

type listFrame struct {
	ordered bool
	index   int
}

type mdWriter struct {
	buf          strings.Builder
	listStack    []listFrame
	inCodeBlock  bool
	inInlineCode bool
}

func (w *mdWriter) render(n *html.Node, ctx blockContext) {
	switch n.Type {
	case html.TextNode:
		w.writeText(n.Data, ctx)
	case html.ElementNode:
		w.renderElement(n, ctx)
	case html.DocumentNode:
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			w.render(c, blockContextRoot)
		}
	default:
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			w.render(c, ctx)
		}
	}
}

func (w *mdWriter) renderElement(n *html.Node, ctx blockContext) {
	tag := strings.ToLower(n.Data)

	switch tag {
	case "p":
		w.ensureBlankLine()
		w.renderChildren(n, blockContextParagraph)
		w.newline()
		w.newline()
	case "br":
		w.newline()
	case "hr":
		w.ensureBlankLine()
		w.writeString("---")
		w.newline()
		w.newline()
	case "h1", "h2", "h3", "h4", "h5", "h6":
		w.ensureBlankLine()
		level := 1
		switch tag {
		case "h2":
			level = 2
		case "h3":
			level = 3
		case "h4":
			level = 4
		case "h5":
			level = 5
		case "h6":
			level = 6
		}
		for i := 0; i < level; i++ {
			w.writeByte('#')
		}
		w.writeByte(' ')
		w.renderChildren(n, blockContextParagraph)
		w.newline()
		w.newline()
	case "strong", "b":
		w.ensureSpaceBeforeInline()
		w.writeByte('*')
		w.writeByte('*')
		w.renderChildren(n, ctx)
		w.writeByte('*')
		w.writeByte('*')
	case "em", "i":
		w.ensureSpaceBeforeInline()
		w.writeByte('*')
		w.renderChildren(n, ctx)
		w.writeByte('*')
	case "s", "del":
		w.ensureSpaceBeforeInline()
		w.writeString("~~")
		w.renderChildren(n, ctx)
		w.writeString("~~")
	case "code":
		if ctx == blockContextCodeBlock {
			for c := n.FirstChild; c != nil; c = c.NextSibling {
				w.render(c, blockContextCodeBlock)
			}
			return
		}
		w.ensureSpaceBeforeInline()
		w.writeByte('`')
		prevInline := w.inInlineCode
		w.inInlineCode = true
		w.renderChildren(n, ctx)
		w.inInlineCode = prevInline
		w.writeByte('`')
	case "pre":
		if isSingleCodeChild(n) {
			w.ensureBlankLine()
			w.writeString("```")
			w.newline()
			w.inCodeBlock = true
			w.renderChildren(n, blockContextCodeBlock)
			w.inCodeBlock = false
			w.newline()
			w.writeString("```")
			w.newline()
			w.newline()
		} else {
			w.ensureBlankLine()
			w.writeString("```")
			w.newline()
			w.inCodeBlock = true
			w.renderChildren(n, blockContextCodeBlock)
			w.inCodeBlock = false
			w.newline()
			w.writeString("```")
			w.newline()
			w.newline()
		}
	case "blockquote":
		w.ensureBlankLine()
		lines := w.captureLines(n, blockContextBlock)
		for _, line := range lines {
			if line == "" {
				w.writeString("> ")
				w.newline()
				continue
			}
			w.writeString("> ")
			w.writeString(line)
			w.newline()
		}
		w.newline()
	case "ul", "ol":
		ordered := tag == "ol"
		w.listStack = append(w.listStack, listFrame{ordered: ordered, index: 0})
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			if c.Type == html.ElementNode && strings.EqualFold(c.Data, "li") {
				w.render(c, blockContextListItem)
			}
		}
		if len(w.listStack) > 0 {
			w.listStack = w.listStack[:len(w.listStack)-1]
		}
		w.newline()
	case "li":
		if len(w.listStack) == 0 {
			w.renderChildren(n, ctx)
			w.newline()
			return
		}
		frame := &w.listStack[len(w.listStack)-1]
		frame.index++
		w.ensureLineStart()
		for i := 1; i < len(w.listStack); i++ {
			w.writeString("  ")
		}
		if frame.ordered {
			w.writeString(strconvItoa(frame.index))
			w.writeString(". ")
		} else {
			w.writeString("- ")
		}
		itemLines := w.captureLines(n, blockContextParagraph)
		for i, line := range itemLines {
			if i == 0 {
				w.writeString(line)
				w.newline()
				continue
			}
			for j := 1; j < len(w.listStack); j++ {
				w.writeString("  ")
			}
			if frame.ordered {
				w.writeString("   ")
			} else {
				w.writeString("  ")
			}
			w.writeString(line)
			w.newline()
		}
	case "a":
		w.ensureSpaceBeforeInline()
		href := getAttr(n, "href")
		text := strings.TrimSpace(w.collectText(n, ctx))
		if href == "" {
			w.writeString(text)
			return
		}
		if text == "" {
			w.writeString(href)
			return
		}
		if text == href {
			w.writeString(href)
			return
		}
		w.writeByte('[')
		w.writeString(text)
		w.writeString("](")
		w.writeString(href)
		w.writeByte(')')
	case "img":
		w.ensureSpaceBeforeInline()
		src := getAttr(n, "src")
		if src == "" {
			return
		}
		alt := getAttr(n, "alt")
		w.writeString("![")
		w.writeString(alt)
		w.writeString("](")
		w.writeString(src)
		w.writeByte(')')
	case "table":
		w.ensureBlankLine()
		w.renderTable(n)
		w.newline()
	case "thead", "tbody", "tfoot", "tr", "th", "td":
		w.renderChildren(n, ctx)
	default:
		w.renderChildren(n, ctx)
	}
}

func (w *mdWriter) renderChildren(n *html.Node, ctx blockContext) {
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		w.render(c, ctx)
	}
}

func (w *mdWriter) writeText(s string, ctx blockContext) {
	if w.inCodeBlock {
		w.writeString(s)
		return
	}
	spaceNeeded := false
	for _, r := range s {
		if unicode.IsSpace(r) {
			spaceNeeded = true
			continue
		}
		if spaceNeeded {
			if w.lastRuneIsSpace() {
				spaceNeeded = false
			} else {
				w.writeByte(' ')
				spaceNeeded = false
			}
		}
		w.writeRune(r)
	}
}

func (w *mdWriter) writeString(s string) {
	if s == "" {
		return
	}
	w.buf.WriteString(s)
}

func (w *mdWriter) writeByte(c byte) {
	w.buf.WriteByte(c)
}

func (w *mdWriter) writeRune(r rune) {
	w.buf.WriteRune(r)
}

func (w *mdWriter) newline() {
	w.buf.WriteByte('\n')
}

func (w *mdWriter) ensureBlankLine() {
	s := w.buf.String()
	if s == "" {
		return
	}
	if strings.HasSuffix(s, "\n\n") {
		return
	}
	if strings.HasSuffix(s, "\n") {
		w.buf.WriteByte('\n')
		return
	}
	w.buf.WriteString("\n\n")
}

func (w *mdWriter) ensureLineStart() {
	s := w.buf.String()
	if s == "" || strings.HasSuffix(s, "\n") {
		return
	}
	w.buf.WriteByte('\n')
}

func (w *mdWriter) trimTrailingSpaces() {
	s := w.buf.String()
	i := len(s)
	for i > 0 {
		r, size := utf8DecodeLastRuneInString(s[:i])
		if !unicode.IsSpace(r) || r == '\n' {
			break
		}
		i -= size
	}
	if i < len(s) {
		w.buf.Reset()
		w.buf.WriteString(s[:i])
	}
}

func (w *mdWriter) lastRuneIsSpace() bool {
	s := w.buf.String()
	if s == "" {
		return false
	}
	r, _ := utf8DecodeLastRuneInString(s)
	return unicode.IsSpace(r)
}

func (w *mdWriter) collectText(n *html.Node, ctx blockContext) string {
	_ = ctx
	return collapseWhitespace(textContent(n))
}

func collapseWhitespace(s string) string {
	var b strings.Builder
	space := false
	for _, r := range s {
		if unicode.IsSpace(r) {
			space = true
			continue
		}
		if space {
			if b.Len() > 0 {
				b.WriteByte(' ')
			}
			space = false
		}
		b.WriteRune(r)
	}
	return b.String()
}

func (w *mdWriter) captureLines(n *html.Node, ctx blockContext) []string {
	var b strings.Builder
	save := w.buf
	w.buf = b
	w.renderChildren(n, ctx)
	content := w.buf.String()
	w.buf = save
	content = strings.ReplaceAll(content, "\r\n", "\n")
	content = strings.TrimRightFunc(content, unicode.IsSpace)
	if content == "" {
		return []string{""}
	}
	lines := strings.Split(content, "\n")
	for i := range lines {
		lines[i] = strings.TrimRightFunc(lines[i], unicode.IsSpace)
	}
	return lines
}

func (w *mdWriter) captureInline(n *html.Node) string {
	var b strings.Builder
	save := w.buf
	w.buf = b
	w.renderChildren(n, blockContextTableCell)
	content := w.buf.String()
	w.buf = save
	content = strings.ReplaceAll(content, "\r\n", "\n")
	content = strings.TrimSpace(content)
	content = collapseWhitespace(content)
	return content
}

func (w *mdWriter) renderTable(table *html.Node) {
	var header []string
	var rows [][]string

	processRow := func(tr *html.Node) {
		var cells []string
		isHeaderRow := false
		for c := tr.FirstChild; c != nil; c = c.NextSibling {
			if c.Type != html.ElementNode {
				continue
			}
			tag := strings.ToLower(c.Data)
			if tag != "th" && tag != "td" {
				continue
			}
			if tag == "th" {
				isHeaderRow = true
			}
			text := w.captureInline(c)
			cells = append(cells, text)
		}
		if len(cells) == 0 {
			return
		}
		if header == nil && isHeaderRow {
			header = cells
			return
		}
		rows = append(rows, cells)
	}

	for sec := table.FirstChild; sec != nil; sec = sec.NextSibling {
		if sec.Type != html.ElementNode {
			continue
		}
		switch strings.ToLower(sec.Data) {
		case "tr":
			for tr := sec; tr != nil; tr = tr.NextSibling {
				if tr.Type == html.ElementNode && strings.EqualFold(tr.Data, "tr") {
					processRow(tr)
				}
			}
		case "thead", "tbody", "tfoot":
			for tr := sec.FirstChild; tr != nil; tr = tr.NextSibling {
				if tr.Type == html.ElementNode && strings.EqualFold(tr.Data, "tr") {
					processRow(tr)
				}
			}
		}
	}

	if header == nil && len(rows) > 0 {
		header = rows[0]
		rows = rows[1:]
	}

	if header == nil {
		for _, r := range rows {
			w.writeString(strings.Join(r, " "))
			w.newline()
		}
		return
	}

	w.writeString("| ")
	w.writeString(strings.Join(header, " | "))
	w.writeString(" |")
	w.newline()
	w.writeString("|")
	for range header {
		w.writeString(" --- |")
	}
	w.newline()
	for _, row := range rows {
		w.writeString("| ")
		w.writeString(strings.Join(row, " | "))
		w.writeString(" |")
		w.newline()
	}
}

func findFirstChildElement(n *html.Node, tag string) *html.Node {
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if c.Type == html.ElementNode && strings.EqualFold(c.Data, tag) {
			return c
		}
	}
	return nil
}

func nextSiblingElement(n *html.Node, tag string) *html.Node {
	for c := n.NextSibling; c != nil; c = c.NextSibling {
		if c.Type == html.ElementNode && strings.EqualFold(c.Data, tag) {
			return c
		}
	}
	return nil
}

func isSingleCodeChild(pre *html.Node) bool {
	if pre.FirstChild == nil || pre.FirstChild.NextSibling != nil {
		return false
	}
	c := pre.FirstChild
	return c.Type == html.ElementNode && strings.EqualFold(c.Data, "code")
}

func utf8DecodeLastRuneInString(s string) (rune, int) {
	for i := len(s) - 1; i >= 0; i-- {
		if (s[i] & 0xC0) != 0x80 {
			r := rune(s[i])
			size := 1
			if s[i]&0x80 == 0 {
				return r, size
			}
			if i+1 < len(s) {
				size++
			}
			if i+2 < len(s) {
				size++
			}
			if i+3 < len(s) {
				size++
			}
			return r, size
		}
	}
	return 0, 0
}

func strconvItoa(i int) string {
	if i == 0 {
		return "0"
	}
	var buf [20]byte
	pos := len(buf)
	n := i
	for n > 0 {
		pos--
		buf[pos] = byte('0' + n%10)
		n /= 10
	}
	return string(buf[pos:])
}

func (w *mdWriter) ensureSpaceBeforeInline() {
	s := w.buf.String()
	if s == "" {
		return
	}
	r, _ := utf8DecodeLastRuneInString(s)
	if r == '\n' || unicode.IsSpace(r) {
		return
	}
	w.buf.WriteByte(' ')
}
