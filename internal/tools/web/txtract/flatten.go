// FlattenDOM flattens irrelevant HTML structure and strips non-essential attributes.

package txtract

import (
	"strings"

	"golang.org/x/net/html"
)

// Tags that map directly to markdown constructs and must be preserved.
// Container-style tags are defined in keepTags.
const (
	tagParagraph = "p"
	tagLink      = "a"
	tagStrong    = "strong"
	tagEm        = "em"
	tagBold      = "b"
	tagItalic    = "i"
	tagUnderline = "u"
	tagStrike    = "s"
	tagDelete    = "del"
	tagSup       = "sup"
	tagSub       = "sub"
	tagBreak     = "br"
	tagRule      = "hr"
)

// Container tags that are kept intact when flattining DOM content
var keepTags = map[string]struct{}{
	"html": {}, "body": {}, "table": {}, "tr": {}, "td": {}, "th": {}, "tbody": {}, "thead": {}, "tfoot": {},
	"ul": {}, "ol": {}, "li": {}, "dl": {}, "dt": {}, "dd": {}, "menu": {}, "dir": {}, "title": {},
	"section": {}, "main": {}, "blockquote": {}, "pre": {}, "code": {}, "video": {},
	"audio": {}, "img": {}, "picture": {}, "source": {},
}

// FlattenDOM walks the html.Node tree and flattens elements in preparation for markdown conversion.
func FlattenDOM(root *html.Node) *html.Node {
	if root == nil {
		return nil
	}
	nodes := cloneNode(root)
	return flatten(nodes)
}

func flatten(n *html.Node) *html.Node {
	if n == nil {
		return nil
	}

	inlineAndBlockTags := map[string]struct{}{
		tagParagraph: {}, tagLink: {}, tagStrong: {}, tagEm: {}, tagBold: {}, tagItalic: {},
		tagUnderline: {}, tagStrike: {}, tagDelete: {}, tagSup: {}, tagSub: {}, tagBreak: {}, tagRule: {},
		"h1": {}, "h2": {}, "h3": {}, "h4": {}, "h5": {}, "h6": {},
	}

	shouldKeep := func(tag string) bool {
		tag = strings.ToLower(tag)
		if _, ok := keepTags[tag]; ok {
			return true
		}
		if _, ok := inlineAndBlockTags[tag]; ok {
			return true
		}
		return false
	}

	// Iterative depth-first traversal to avoid recursive overhead.
	stack := []*html.Node{n}

	for len(stack) > 0 {
		cur := stack[len(stack)-1]
		stack = stack[:len(stack)-1]

		// When a hoisted node is popped, it may itself be flattenable (e.g. div wrapping only an <a>).
		if cur.Parent != nil && cur.Type == html.ElementNode && !shouldKeep(strings.ToLower(cur.Data)) {
			parent := cur.Parent
			if cur.FirstChild != nil {
				for gc := cur.FirstChild; gc != nil; {
					gNext := gc.NextSibling
					cur.RemoveChild(gc)
					parent.InsertBefore(gc, cur)
					if gc.Type == html.ElementNode || gc.FirstChild != nil {
						stack = append(stack, gc)
					}
					gc = gNext
				}
			}
			parent.RemoveChild(cur)
			continue
		}

		for child := cur.FirstChild; child != nil; {
			next := child.NextSibling

			if child.Type == html.ElementNode {
				tag := strings.ToLower(child.Data)
				if !shouldKeep(tag) {
					// If the element has children, splice them into the parent in place of the element.
					if child.FirstChild != nil {
						for gc := child.FirstChild; gc != nil; {
							gNext := gc.NextSibling
							child.RemoveChild(gc)
							cur.InsertBefore(gc, child)
							// New child nodes must be processed as well.
							if gc.Type == html.ElementNode || gc.FirstChild != nil {
								stack = append(stack, gc)
							}
							gc = gNext
						}
					}
					// Remove the flattened element itself.
					cur.RemoveChild(child)
				} else {
					// Preserve element, continue traversal.
					stack = append(stack, child)
				}
			}

			child = next
		}
	}

	return n
}
