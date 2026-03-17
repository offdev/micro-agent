// FlattenDOM flattens irrelevant HTML structure and strips non-essential attributes.

package txtract

import (
	"strings"

	"golang.org/x/net/html"
)

// Allowed attribute keys (case-insensitive). All other attributes are removed.
var allowedAttrs = map[string]struct{}{
	"id": {}, "class": {}, "src": {}, "href": {},
}

// Tags that are always flattened (replaced by their children).
var flattenTags = map[string]struct{}{
	"font": {}, "center": {}, "span": {}, "i": {}, "b": {},
}

// Container tags that are flattened when they have a single element child (unwrap).
var containerTags = map[string]struct{}{
	"div": {}, "nav": {}, "section": {}, "header": {}, "footer": {},
	"main": {}, "article": {}, "aside": {},
}

// FlattenDOM walks the html.Node tree and flattens elements that are irrelevant to content,
// context, or semantics (style, font, center, span, i, b, empty containers, and single-child
// wrappers). Attributes are reduced to id, class, src, and href only.
// The input tree is not mutated; returns the root of a new tree, or nil if nothing remains.
func FlattenDOM(root *html.Node) *html.Node {
	if root == nil {
		return nil
	}
	nodes := flatten(root)
	return singleRoot(nodes)
}

// flatten returns the list of nodes that replace n (0, 1, or more after unwrapping).
func flatten(n *html.Node) []*html.Node {
	if n == nil {
		return nil
	}
	switch n.Type {
	case html.TextNode:
		return []*html.Node{&html.Node{Type: html.TextNode, Data: n.Data}}
	//	case html.ElementNode:
	default:
		return flattenElement(n)
	}
}

func flattenElement(n *html.Node) []*html.Node {
	tag := strings.ToLower(n.Data)
	children := flattenChildren(n)

	if _, alwaysFlatten := flattenTags[tag]; alwaysFlatten {
		return children
	}
	if len(children) == 0 || isOnlyWhitespace(children) {
		return nil
	}
	// Unwrap container that has exactly one element child (ignore text nodes).
	if _, isContainer := containerTags[tag]; isContainer {
		var single *html.Node
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			if c.Type == html.ElementNode {
				if single != nil {
					single = nil
					break
				}
				single = c
			}
		}
		if single != nil {
			return flatten(single)
		}
	}

	out := &html.Node{
		Type:     html.ElementNode,
		Data:     n.Data,
		DataAtom: n.DataAtom,
		Attr:     filterAttrs(n.Attr),
	}
	for _, c := range children {
		out.AppendChild(c)
	}
	return []*html.Node{out}
}

func flattenChildren(n *html.Node) []*html.Node {
	var list []*html.Node
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		list = append(list, flatten(c)...)
	}
	return list
}

func isOnlyWhitespace(nodes []*html.Node) bool {
	for _, n := range nodes {
		if n.Type != html.TextNode {
			return false
		}
		if strings.TrimSpace(n.Data) != "" {
			return false
		}
	}
	return true
}

func filterAttrs(attr []html.Attribute) []html.Attribute {
	var out []html.Attribute
	for _, a := range attr {
		key := strings.ToLower(a.Key)
		if _, ok := allowedAttrs[key]; ok {
			out = append(out, html.Attribute{Key: a.Key, Val: a.Val})
		}
	}
	return out
}

func singleRoot(nodes []*html.Node) *html.Node {
	switch len(nodes) {
	case 0:
		return nil
	case 1:
		return nodes[0]
	default:
		root := &html.Node{Type: html.ElementNode, Data: "div"}
		for _, n := range nodes {
			root.AppendChild(n)
		}
		return root
	}
}
