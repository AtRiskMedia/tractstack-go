package templates

import (
	"sort"
	"strings"

	"github.com/AtRiskMedia/tractstack-go/internal/domain/entities/rendering"
	"golang.org/x/net/html"
)

// CreativeCheckItem is one thing a creative pane's tree holds that will not
// work as its author meant. The kinds are the browser's ingest report kinds.
type CreativeCheckItem struct {
	Kind   string   `json:"kind"`
	Count  int      `json:"count"`
	Detail []string `json:"detail"`
}

// CreativeCheck is what CheckCreativeTree found.
type CreativeCheck struct {
	Items []CreativeCheckItem `json:"items"`
}

const (
	// CheckElementRemoved: an element the sanitizer removes when the pane is served.
	CheckElementRemoved = "element-removed"
	// CheckTextNotEditable: text outside a heading, paragraph or list item. The
	// editor can never reach it. A link's or button's own label is not counted:
	// that it is final is a rule of the editor, not a fault of the pane.
	CheckTextNotEditable = "text-not-editable"
	// CheckLinkNotConfigurable: a link, button or image inside an editable
	// element. The editor gives it no handle, so its destination cannot be set.
	CheckLinkNotConfigurable = "link-not-configurable"
	// CheckLinkUnset: a link with no destination and no action.
	CheckLinkUnset = "link-unset"
)

// CheckCreativeTree says what in a creative pane's tree will be lost or out of
// the editor's reach. Nothing here keeps a list of its own: what is removed is
// found by serving the tree through the real policy and counting what did not
// come out, and what is editable is isEditableTag, the renderer's own rule.
func CheckCreativeTree(tree []rendering.HTMLASTNode) CreativeCheck {
	check := CreativeCheck{Items: []CreativeCheckItem{}}

	renderer := &HastRenderer{}
	body := renderer.renderBody(tree)
	before := countElements(body)
	after := countElements(renderer.policy().Sanitize(body))

	policy := renderer.policy()
	walk := creativeWalk{hrefKept: func(href string) bool {
		probe := policy.Sanitize(`<a href="` + html.EscapeString(href) + `">x</a>`)
		return strings.Contains(probe, "href=")
	}}
	for _, node := range tree {
		walk.visit(node, false, false)
	}

	// A link the policy removed because it was left with no destination is
	// reported as an unset link, not as a removed element.
	removed := map[string]int{}
	for tag, count := range before {
		if lost := count - after[tag]; lost > 0 {
			removed[tag] = lost
		}
	}
	if lost := removed["a"] - walk.unsetLinks; lost > 0 {
		removed["a"] = lost
	} else {
		delete(removed, "a")
	}

	if len(removed) > 0 {
		item := CreativeCheckItem{Kind: CheckElementRemoved}
		for tag, count := range removed {
			item.Count += count
			item.Detail = append(item.Detail, tag)
		}
		sort.Strings(item.Detail)
		check.Items = append(check.Items, item)
	}
	if walk.looseText > 0 {
		check.Items = append(check.Items, CreativeCheckItem{Kind: CheckTextNotEditable, Count: walk.looseText, Detail: []string{}})
	}
	if walk.buriedLinks > 0 {
		check.Items = append(check.Items, CreativeCheckItem{Kind: CheckLinkNotConfigurable, Count: walk.buriedLinks, Detail: []string{}})
	}
	if walk.unsetLinks > 0 {
		check.Items = append(check.Items, CreativeCheckItem{Kind: CheckLinkUnset, Count: walk.unsetLinks, Detail: []string{}})
	}
	return check
}

type creativeWalk struct {
	looseText   int
	buriedLinks int
	unsetLinks  int
	// hrefKept asks the policy whether it serves a link's destination.
	hrefKept func(href string) bool
}

// visit walks one node. inEditable says an ancestor is an editable element;
// inLabel says an ancestor is a link or button, whose text is its label.
func (w *creativeWalk) visit(node rendering.HTMLASTNode, inEditable, inLabel bool) {
	if node.Tag == "text" {
		if !inEditable && !inLabel && strings.TrimSpace(node.Text) != "" {
			w.looseText++
		}
		return
	}

	switch node.Tag {
	// What these hold is not text a visitor reads.
	case "svg", "script", "style":
		return
	case "a", "button", "img":
		if inEditable {
			w.buriedLinks++
		}
	}
	if node.Tag == "a" && w.isUnsetLink(node.Attrs) {
		w.unsetLinks++
	}

	editable := inEditable || isEditableTag(node.Tag)
	label := inLabel || node.Tag == "a" || node.Tag == "button"
	for _, child := range node.Children {
		w.visit(child, editable, label)
	}
}

// isUnsetLink reports a link that will be served with no destination and has
// no action of its own: its href is missing, empty or "#", or is one the policy
// does not serve (javascript:, tel:).
func (w *creativeWalk) isUnsetLink(attrs map[string]string) bool {
	if strings.TrimSpace(attrs["data-callback"]) != "" {
		return false
	}
	href := strings.TrimSpace(attrs["href"])
	return href == "" || !w.hrefKept(href)
}

// countElements counts the start tags in a piece of HTML, by tag name.
func countElements(fragment string) map[string]int {
	counts := map[string]int{}
	tokenizer := html.NewTokenizer(strings.NewReader(fragment))
	for {
		switch tokenizer.Next() {
		case html.ErrorToken:
			return counts
		case html.StartTagToken, html.SelfClosingTagToken:
			name, _ := tokenizer.TagName()
			counts[string(name)]++
		}
	}
}
