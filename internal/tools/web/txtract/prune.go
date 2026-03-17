// PruneDOM
//  prunes HTML nodes whose attributes match defined patterns.

package txtract

import (
	"regexp"
	"strings"

	"golang.org/x/net/html"
)

// Prune nodes with attributes that match the regex patterns.
// TODO: this should be moved to independent domain specific pruning rules.
var pruneNodeswithAttrs = map[string][]string{
	//"href":  {"^#.*"},
	"class": {
		"nomobile", "vector-sticky-pinned-container", "vector-header-container",
		"mw-footer-container", "nav-menu", "js-react-sidebar", "blankslate-"},
	"id":          {"catlinks", "react-duckbar", "header", "^ra-.*$", "feedback"},
	"role":        {"navigation"},
	"aria-hidden": {"true"},
	"data-layout": {"ad", "header", "footer"},
}

// Allowed attribute keys (case-insensitive). All other attributes are removed during clean.
var allowedAttrs = map[string]struct{}{
	"id": {}, "class": {}, "src": {}, "href": {},
}

// pruneTags lists element tag names to remove. Keys must be lowercase.
var pruneTags = map[string]struct{}{
	"script": {}, "style": {}, "noscript": {}, "iframe": {}, "meta": {}, "link": {},
	"svg": {}, "path": {}, "nav": {}, "footer": {}, "header": {}, "template": {},
}

var compiledPrunePatterns map[string][]*regexp.Regexp

func init() {
	compiledPrunePatterns = make(map[string][]*regexp.Regexp, len(pruneNodeswithAttrs))
	for attr, patterns := range pruneNodeswithAttrs {
		compiled := make([]*regexp.Regexp, 0, len(patterns))
		for _, p := range patterns {
			compiled = append(compiled, regexp.MustCompile(p))
		}
		compiledPrunePatterns[attr] = compiled
	}
}

// PruneDOM
//
//	walks the html.Node tree and removes any element node whose
//
// attribute value matches a prune pattern. The input tree is not mutated;
// returns the root of a new tree, or nil if the root is pruned.
func PruneDOM(root *html.Node) *html.Node {
	if root == nil {
		return nil
	}
	return cleanWalk(root, "")
}

func cleanWalk(n *html.Node, nodePath string) *html.Node {
	if n.Type == html.ElementNode && shouldPrune(n) {
		return nil
	}
	c := newNode(n.Type, n.Data, n.DataAtom, filterAttrs(n.Attr))
	for child := n.FirstChild; child != nil; child = child.NextSibling {
		if kept := cleanWalk(child, nodePath); kept != nil {
			c.AppendChild(kept)
		}
	}
	return c
}

func shouldPrune(n *html.Node) bool {
	if n.Type == html.ElementNode {
		if _, ok := pruneTags[strings.ToLower(n.Data)]; ok {
			return true
		}
	}
	for attr, patterns := range compiledPrunePatterns {
		val := getAttr(n, attr)
		if val == "" {
			continue
		}
		for _, re := range patterns {
			if re.MatchString(val) {
				return true
			}
		}
	}
	return false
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
