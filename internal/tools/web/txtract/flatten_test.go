package txtract

import (
	"strings"
	"testing"

	"golang.org/x/net/html"
)

func TestFlattenDOM_example(t *testing.T) {
	input := `<div class="vector-main-menu-container">
  <div id="mw-navigation">
    <nav id="mw-panel" class="vector-main-menu-landmark" aria-label="Site">
      <div id="vector-main-menu-pinned-container" class="vector-pinned-container" title="Main menu">
        Some <b>actual</b> <a href="http://link.com/somewhere">CONTENT</a>!!!
      </div>
    </nav>
  </div>
</div>`
	doc, err := html.Parse(strings.NewReader(input))
	if err != nil {
		t.Fatal(err)
	}
	// Find first div (fragment root or body's content)
	root := firstDiv(doc)
	if root == nil {
		t.Fatal("could not find root div")
	}

	got := FlattenDOM(root)
	if got == nil {
		t.Fatal("FlattenDOM returned nil")
	}
	if got.Type != html.ElementNode || got.Data != "div" {
		t.Errorf("root: want div element, got type=%d data=%q", got.Type, got.Data)
	}
	id := getAttr(got, "id")
	class := getAttr(got, "class")
	title := getAttr(got, "title")
	if id != "vector-main-menu-pinned-container" {
		t.Errorf("id: want vector-main-menu-pinned-container, got %q", id)
	}
	if class != "vector-pinned-container" {
		t.Errorf("class: want vector-pinned-container, got %q", class)
	}
	if title != "" {
		t.Errorf("title should be stripped, got %q", title)
	}
	text := textContent(got)
	wantText := "Some actual CONTENT!!!"
	if strings.TrimSpace(text) != wantText {
		t.Errorf("text content: want %q, got %q", wantText, strings.TrimSpace(text))
	}
	// Should have single <a href="...">
	var link *html.Node
	for c := got.FirstChild; c != nil; c = c.NextSibling {
		if c.Type == html.ElementNode && c.Data == "a" {
			link = c
			break
		}
	}
	if link == nil {
		t.Fatal("expected one <a> child")
	}
	if getAttr(link, "href") != "http://link.com/somewhere" {
		t.Errorf("a href: want http://link.com/somewhere, got %q", getAttr(link, "href"))
	}
	// <b> should be flattened away (no <b> in output)
	var hasB func(*html.Node) bool
	hasB = func(n *html.Node) bool {
		if n.Type == html.ElementNode && n.Data == "b" {
			return true
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			if hasB(c) {
				return true
			}
		}
		return false
	}
	if hasB(got) {
		t.Error("<b> should be flattened away")
	}
}

func firstDiv(n *html.Node) *html.Node {
	if n == nil {
		return nil
	}
	if n.Type == html.ElementNode && n.Data == "div" {
		return n
	}
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if d := firstDiv(c); d != nil {
			return d
		}
	}
	return nil
}
