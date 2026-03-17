// CleanDOMWikipedia prunes HTML nodes whose attributes match Wikipedia-style patterns.

package txtract

import (
	"regexp"
	"strings"

	"golang.org/x/net/html"
)

// Prune nodes with attributes that match the regex patterns.
var pruneNodeswithAttrs = map[string][]string{
	//"href":  {"^#.*"},
	"class":       {"nomobile", "vector-sticky-pinned-container", "vector-header-container", "mw-footer-container"},
	"id":          {"catlinks", "react-duckbar", "header"},
	"role":        {"navigation"},
	"aria-hidden": {"true"},
}

// pruneTags lists element tag names to remove. Keys must be lowercase.
var pruneTags = map[string]struct{}{
	"script": {}, "style": {}, "noscript": {}, "iframe": {},
	"svg": {}, "path": {}, "nav": {}, "footer": {}, "header": {},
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

// CleanDOMWikipedia walks the html.Node tree and removes any element node whose
// attribute value matches a prune pattern (e.g. href with nofollow/noopener/^#.*,
// target _self/_parent/_top). The input tree is not mutated; returns the root of
// a new tree, or nil if the root is pruned.
func CleanDOMWikipedia(root *html.Node) *html.Node {
	if root == nil {
		return nil
	}
	return cleanWalk(root)
}

func cleanWalk(n *html.Node) *html.Node {
	if n.Type == html.ElementNode && shouldPrune(n) {
		return nil
	}
	c := &html.Node{
		Type:     n.Type,
		Data:     n.Data,
		DataAtom: n.DataAtom,
		Attr:     append([]html.Attribute(nil), n.Attr...),
	}
	for child := n.FirstChild; child != nil; child = child.NextSibling {
		if kept := cleanWalk(child); kept != nil {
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
		val := getAttrClean(n, attr)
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

func getAttrClean(n *html.Node, key string) string {
	key = strings.ToLower(key)
	for _, a := range n.Attr {
		if strings.ToLower(a.Key) == key {
			return a.Val
		}
	}
	return ""
}
