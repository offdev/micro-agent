// Package txtract provides main-content extraction from HTML for use by web_fetch or other callers.
package txtract

import (
	"strings"
	"unicode"

	"golang.org/x/net/html"
)

const (
	minContentChars   = 25
	charsPerScoreUnit = 100
	maxCharsBonus     = 3
	classWeightPos    = 25
	classWeightNeg    = -25
)

// Substrings for excluding candidates: class/id matching UNLIKELY and not MAYBE.
// Matches codeberg.org/readeck/go-readability/v2 internal/re2go grab-article.re.
var (
	unlikelyCandidateSubstrings = []string{
		"-ad-", "ai2html", "banner", "breadcrumbs", "combx", "comment", "community", "cover-wrap",
		"disqus", "extra", "footer", "gdpr", "header", "legends", "menu", "related", "remark",
		"replies", "rss", "shoutbox", "sidebar", "skyscraper", "social", "sponsor", "supplemental",
		"ad-break", "agegate", "pagination", "pager", "popup", "yom-remote",
	}
	maybeCandidateSubstrings = []string{
		"and", "article", "body", "column", "content", "main", "mathjax", "shadow",
	}
)

// Positive/negative class/id substrings for scoring.
// Matches codeberg.org/readeck/go-readability/v2 internal/re2go class-weight.re
// (positive list and isNegativeClass2; "media" and "scroll" omitted per v2; word-boundary
// hid/hidden/d-none handled in isNegativeWordBoundary).
var (
	positiveSubstrings = []string{
		"article", "body", "content", "entry", "hentry", "h-entry", "main", "page",
		"pagination", "post", "text", "blog", "story",
	}
	negativeSubstrings = []string{
		"-ad-", "banner", "combx", "comment", "com-", "contact", "footer", "gdpr",
		"masthead", "meta", "outbrain", "promo", "related", "share", "shoutbox",
		"sidebar", "skyscraper", "sponsor", "shopping", "tags", "widget",
	}
)

// tagWeights: base score adjustment by tag (go-readability v2 parser initializeNode).
// div +5; pre, td, blockquote +3; address, ol, ul, dl, dd, dt, li, form -3; h1–h6, th -5.
var tagWeights = map[string]float64{
	"div": 5, "pre": 3, "td": 3, "blockquote": 3,
	"address": -3, "form": -3, "ul": -3, "ol": -3, "dl": -3, "dd": -3, "dt": -3, "li": -3,
	"h1": -5, "h2": -5, "h3": -5, "h4": -5, "h5": -5, "h6": -5, "th": -5,
}

// candidateTags: element tags to score (go-readability v2 Parser.TagsToScore).
var candidateTags = map[string]struct{}{
	"section": {}, "h2": {}, "h3": {}, "h4": {}, "h5": {}, "h6": {}, "p": {}, "td": {}, "pre": {},
}

// ExtractMainContent returns the main readable content of root as a new div subtree, or nil if none.
// root may be a document node (body is used) or a body/element. The input tree is not mutated.
// Caller owns the returned node; typical use is to render it to HTML or plain text (e.g. from web_fetch).
// O(n) in node count; works on a clone and uses a readability-style scoring pass over candidate elements.
func ExtractMainContent(root *html.Node) *html.Node {
	if root == nil {
		return nil
	}
	work := root
	if root.Type == html.DocumentNode {
		body := findBody(root)
		if body == nil {
			return nil
		}
		work = body
	}
	clone := cloneNode(work)
	if clone == nil {
		return nil
	}
	prep(clone)
	scores := scoreCandidates(clone)
	top := chooseTopCandidate(clone, scores)
	if top == nil {
		return nil
	}
	out := &html.Node{Type: html.ElementNode, Data: "div", DataAtom: 0}
	if top == clone {
		for c := clone.FirstChild; c != nil; {
			next := c.NextSibling
			clone.RemoveChild(c)
			out.AppendChild(c)
			c = next
		}
	} else {
		if top.Parent != nil {
			top.Parent.RemoveChild(top)
		}
		out.AppendChild(top)
	}
	cleanup(out)
	return out
}

func findBody(doc *html.Node) *html.Node {
	for c := doc.FirstChild; c != nil; c = c.NextSibling {
		if c.Type == html.ElementNode && strings.EqualFold(c.Data, "body") {
			return c
		}
	}
	return nil
}

func cloneNode(n *html.Node) *html.Node {
	if n == nil {
		return nil
	}
	c := &html.Node{
		Type:     n.Type,
		Data:     n.Data,
		DataAtom: n.DataAtom,
		Attr:     append([]html.Attribute(nil), n.Attr...),
	}
	for child := n.FirstChild; child != nil; child = child.NextSibling {
		c.AppendChild(cloneNode(child))
	}
	return c
}

func getAttr(n *html.Node, key string) string {
	key = strings.ToLower(key)
	for _, a := range n.Attr {
		if strings.ToLower(a.Key) == key {
			return a.Val
		}
	}
	return ""
}

func firstElementChild(n *html.Node) *html.Node {
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if c.Type == html.ElementNode {
			return c
		}
	}
	return nil
}

func nextElementSibling(n *html.Node) *html.Node {
	for c := n.NextSibling; c != nil; c = c.NextSibling {
		if c.Type == html.ElementNode {
			return c
		}
	}
	return nil
}

func textContent(n *html.Node) string {
	var b strings.Builder
	var visit func(*html.Node)
	visit = func(node *html.Node) {
		if node.Type == html.TextNode {
			b.WriteString(node.Data)
		}
		for c := node.FirstChild; c != nil; c = c.NextSibling {
			visit(c)
		}
	}
	visit(n)
	return b.String()
}

func hasTextContent(n *html.Node) bool {
	if n.Type == html.TextNode && strings.TrimSpace(n.Data) != "" {
		return true
	}
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if hasTextContent(c) {
			return true
		}
	}
	return false
}

func countCharsAndCommas(s string) (chars, commas int) {
	for _, r := range s {
		if unicode.IsSpace(r) {
			continue
		}
		chars++
		if r == ',' {
			commas++
		}
	}
	return chars, commas
}

func linkDensity(n *html.Node) float64 {
	total := 0
	linkText := 0
	var visit func(*html.Node, bool)
	visit = func(node *html.Node, insideLink bool) {
		if node.Type == html.TextNode {
			l := len(strings.TrimSpace(node.Data))
			total += l
			if insideLink {
				linkText += l
			}
			return
		}
		if node.Type == html.ElementNode {
			inLink := insideLink || strings.EqualFold(node.Data, "a")
			for c := node.FirstChild; c != nil; c = c.NextSibling {
				visit(c, inLink)
			}
		}
	}
	visit(n, false)
	if total == 0 {
		return 0
	}
	return float64(linkText) / float64(total)
}

// isNegativeWordBoundary matches go-readability v2 IsNegativeClass1: (^| )(hid|hidden|d-none)( |$).
func isNegativeWordBoundary(combined string) bool {
	lower := strings.ToLower(strings.TrimSpace(combined))
	words := []string{"hid", "hidden", "d-none"}
	for _, w := range words {
		if lower == w {
			return true
		}
		if strings.HasSuffix(lower, " "+w) || strings.HasPrefix(lower, w+" ") || strings.Contains(lower, " "+w+" ") {
			return true
		}
	}
	return false
}

func classWeight(class, id string) float64 {
	combined := strings.ToLower(strings.TrimSpace(class + " " + id))
	if isNegativeWordBoundary(combined) {
		return classWeightNeg
	}
	for _, s := range negativeSubstrings {
		if strings.Contains(combined, s) {
			return classWeightNeg
		}
	}
	for _, s := range positiveSubstrings {
		if strings.Contains(combined, s) {
			return classWeightPos
		}
	}
	return 0
}

func prep(n *html.Node) {
	var remove []*html.Node
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if c.Type == html.ElementNode {
			switch strings.ToLower(c.Data) {
			case "script", "style":
				remove = append(remove, c)
			default:
				prep(c)
			}
		}
	}
	for _, r := range remove {
		n.RemoveChild(r)
	}
}

func scoreCandidates(root *html.Node) map[*html.Node]float64 {
	scores := make(map[*html.Node]float64)
	var candidates []*html.Node
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type != html.ElementNode {
			for c := n.FirstChild; c != nil; c = c.NextSibling {
				walk(c)
			}
			return
		}
		tag := strings.ToLower(n.Data)
		if _, ok := candidateTags[tag]; ok {
			if hasUnlikelyClassOrID(n) {
				for c := n.FirstChild; c != nil; c = c.NextSibling {
					walk(c)
				}
				return
			}
			if !hasTextContent(n) {
				for c := n.FirstChild; c != nil; c = c.NextSibling {
					walk(c)
				}
				return
			}
			candidates = append(candidates, n)
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(root)

	for _, cand := range candidates {
		text := textContent(cand)
		chars, commas := countCharsAndCommas(text)
		if chars < minContentChars {
			continue
		}
		base := 1.0 + float64(commas+1)
		if chars > 0 {
			bonus := chars / charsPerScoreUnit
			if bonus > maxCharsBonus {
				bonus = maxCharsBonus
			}
			base += float64(bonus)
		}
		ld := linkDensity(cand)
		base *= 1.0 - ld
		scores[cand] = base
	}

	// Propagate to ancestors with divisor 1 (parent), 2 (grandparent), then level*3.
	// Ancestor score is initialized once with tag weight + class weight, then sum of base/div from descendants.
	candidateSet := make(map[*html.Node]struct{})
	for _, c := range candidates {
		candidateSet[c] = struct{}{}
	}
	for _, cand := range candidates {
		base := scores[cand]
		level := 0
		for p := cand.Parent; p != nil && p != root; p = p.Parent {
			level++
			div := 1.0
			if level == 1 {
				div = 1
			} else if level == 2 {
				div = 2
			} else {
				div = float64(level-1) * 3
			}
			if _, isCand := candidateSet[p]; !isCand {
				if _, seen := scores[p]; !seen {
					tag := strings.ToLower(p.Data)
					tw := tagWeights[tag]
					cw := float64(0)
					if p.Type == html.ElementNode {
						cw = classWeight(getAttr(p, "class"), getAttr(p, "id"))
					}
					scores[p] = tw + cw
				}
			}
			scores[p] += base / div
		}
	}
	return scores
}

// hasUnlikelyClassOrID returns true if class/id matches UNLIKELY and does not match MAYBE (strip candidate).
func hasUnlikelyClassOrID(n *html.Node) bool {
	combined := strings.ToLower(getAttr(n, "class") + " " + getAttr(n, "id"))
	hasUnlikely := false
	for _, s := range unlikelyCandidateSubstrings {
		if strings.Contains(combined, s) {
			hasUnlikely = true
			break
		}
	}
	if !hasUnlikely {
		return false
	}
	for _, s := range maybeCandidateSubstrings {
		if strings.Contains(combined, s) {
			return false
		}
	}
	return true
}

func chooseTopCandidate(root *html.Node, scores map[*html.Node]float64) *html.Node {
	var best *html.Node
	bestScore := -1e9
	for node, s := range scores {
		if s > bestScore {
			bestScore = s
			best = node
		}
	}
	if best == nil || best == root {
		return root
	}
	return best
}

func cleanup(n *html.Node) {
	var remove []*html.Node
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if c.Type == html.ElementNode {
			switch strings.ToLower(c.Data) {
			case "form", "iframe", "script", "input", "button":
				remove = append(remove, c)
			default:
				cleanup(c)
			}
		}
	}
	for _, r := range remove {
		n.RemoveChild(r)
	}
}
