// DOM helpers shared by extraction, flattening, and cleaning.
package txtract

import (
	"strings"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

// getAttr returns the value of the first attribute whose key matches key (case-insensitive).
// Intended for class, id, role, etc. O(len(n.Attr)); no allocations beyond key lowercasing.
// Returns "" if the attribute is not present.
func getAttr(n *html.Node, key string) string {
	key = strings.ToLower(key)
	for _, a := range n.Attr {
		if strings.ToLower(a.Key) == key {
			return a.Val
		}
	}
	return ""
}

// newNode returns a new html.Node with the given type, data, dataAtom, and attr; no children.
// Used by cloneNode and cleanWalk. Caller owns the returned node. attr may be nil.
func newNode(typ html.NodeType, data string, dataAtom atom.Atom, attr []html.Attribute) *html.Node {
	return &html.Node{
		Type:     typ,
		Data:     data,
		DataAtom: dataAtom,
		Attr:     attr,
	}
}
