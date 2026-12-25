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
	if walk.unsetLinks > 0 {
		check.Items = append(check.Items, CreativeCheckItem{Kind: CheckLinkUnset, Count: walk.unsetLinks, Detail: []string{}})
	}
	return check
}

type creativeWalk struct {
	looseText  int
	unsetLinks int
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
// does not serve (javascript:).
func (w *creativeWalk) isUnsetLink(attrs map[string]string) bool {
	if strings.TrimSpace(attrs["data-callback"]) != "" {
		return false
	}
	href := strings.TrimSpace(attrs["href"])
	return href == "" || !w.hrefKept(href)
}

// unsetHref is what a link points to until its destination is set.
const unsetHref = "#"

// ServedTree returns a creative pane's tree as the live page serves it: every
// element and attribute the policy removes is gone from it. It is what the
// editor stores, so that a pane holds nothing a visitor is never sent.
//
// Whether an element is served, and which of its attributes, depends only on
// its own tag and attributes, so each element is put to the real policy alone.
//   - A removed element's children take its place, as on the page. Where the
//     policy also drops what the element holds (script, style, iframe), that
//     goes too.
//   - An element whose tag is not a plain name is dropped whole, as renderNode
//     drops it.
//   - The attributes the editor keeps for itself stay (creative.EditorAttributes).
//   - A link is never removed, and an address the policy does not serve becomes
//     "#": a link with no destination is one the user has yet to set, and the
//     check reports it as that.
func ServedTree(tree []rendering.HTMLASTNode) []rendering.HTMLASTNode {
	renderer := &HastRenderer{}
	walk := servedWalk{renderer: renderer, policy: renderer.policy()}
	return walk.nodes(tree)
}

type servedWalk struct {
	renderer *HastRenderer
	policy   interface{ Sanitize(string) string }
}

// servedProbe stands in for an element's content while the element is asked
// about alone. No pane's text can be mistaken for it: text is escaped.
const servedProbe = "t8k-served-probe"

func (w *servedWalk) nodes(in []rendering.HTMLASTNode) []rendering.HTMLASTNode {
	out := make([]rendering.HTMLASTNode, 0, len(in))
	for _, node := range in {
		out = append(out, w.node(node)...)
	}
	return out
}

func (w *servedWalk) node(node rendering.HTMLASTNode) []rendering.HTMLASTNode {
	if node.Tag == "text" {
		return []rendering.HTMLASTNode{node}
	}
	if !plainTagName.MatchString(node.Tag) {
		return nil
	}
	tag := strings.ToLower(node.Tag)
	kept, served, content := w.ask(node)
	isLink := tag == "a"

	if !kept && !isLink {
		if !content {
			return nil
		}
		return w.nodes(node.Children)
	}

	result := rendering.HTMLASTNode{Tag: node.Tag, ID: node.ID}
	for name, value := range node.Attrs {
		lower := strings.ToLower(name)
		switch {
		case !plainAttrName.MatchString(name) || isAuthorScriptAttr(name):
			// renderNode never writes these.
		case kept && served[lower], creative.editorOnly[lower]:
			w.set(&result, name, value)
		case isLink && lower == "href":
			w.set(&result, name, unsetHref)
		}
	}
	if !isVoidTag(tag) {
		if children := w.nodes(node.Children); len(children) > 0 {
			result.Children = children
		}
	}
	return []rendering.HTMLASTNode{result}
}

func (w *servedWalk) set(node *rendering.HTMLASTNode, name, value string) {
	if node.Attrs == nil {
		node.Attrs = map[string]string{}
	}
	node.Attrs[name] = value
}

// ask puts one element, without its children, to the policy. It reports whether
// the element comes out, the names of the attributes that come out with it, and
// whether what the element holds comes out.
func (w *servedWalk) ask(node rendering.HTMLASTNode) (kept bool, attrs map[string]bool, content bool) {
	tag := strings.ToLower(node.Tag)
	alone := rendering.HTMLASTNode{Tag: node.Tag, Attrs: node.Attrs}
	if !isVoidTag(tag) {
		alone.Children = []rendering.HTMLASTNode{{Tag: "text", Text: servedProbe}}
	}
	var sb strings.Builder
	w.renderer.renderNode(&sb, alone)
	out := w.policy.Sanitize(sb.String())
	content = strings.Contains(out, servedProbe)

	tokenizer := html.NewTokenizer(strings.NewReader(out))
	if kind := tokenizer.Next(); kind != html.StartTagToken && kind != html.SelfClosingTagToken {
		return false, nil, content
	}
	name, hasAttr := tokenizer.TagName()
	if string(name) != tag {
		return false, nil, content
	}
	attrs = map[string]bool{}
	for hasAttr {
		var key []byte
		key, _, hasAttr = tokenizer.TagAttr()
		attrs[string(key)] = true
	}
	return true, attrs, content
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
