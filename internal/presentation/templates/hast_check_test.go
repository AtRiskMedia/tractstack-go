package templates

import (
	"reflect"
	"strings"
	"testing"

	"github.com/AtRiskMedia/tractstack-go/internal/domain/entities/rendering"
)

func astEl(tag string, attrs map[string]string, children ...rendering.HTMLASTNode) rendering.HTMLASTNode {
	return rendering.HTMLASTNode{Tag: tag, Attrs: attrs, Children: children}
}

func astText(value string) rendering.HTMLASTNode {
	return rendering.HTMLASTNode{Tag: "text", Text: value}
}

func checkItem(check CreativeCheck, kind string) *CreativeCheckItem {
	for i := range check.Items {
		if check.Items[i].Kind == kind {
			return &check.Items[i]
		}
	}
	return nil
}

// What the policy keeps and removes. This table is the creative contract as the
// code enforces it. Two texts state it to a model and must change with it:
// "rules.creative" in astro-tractstack templates/src/constants/prompts.json, and
// the "Creative pane HTML" block of
// templates/src/components/storykeep/extend/extendGuideContent.ts.
func TestCreativeContract(t *testing.T) {
	kept := []string{
		"section", "div", "article", "aside", "figure", "figcaption",
		"h1", "h2", "h3", "h4", "h5", "h6", "p", "ul", "ol", "li", "blockquote",
		"span", "strong", "em", "small", "mark", "sup", "time",
		"button", "svg",
	}
	removed := []string{
		"header", "nav", "main", "footer",
		"form", "input", "textarea", "select", "label",
		"video", "iframe", "picture", "script", "style",
	}

	for _, tag := range kept {
		check := CheckCreativeTree([]rendering.HTMLASTNode{astEl("div", nil, astEl(tag, map[string]string{"class": "x"}))})
		if item := checkItem(check, CheckElementRemoved); item != nil {
			t.Errorf("<%s> should be kept, but the check reports %v removed", tag, item.Detail)
		}
	}
	for _, tag := range removed {
		check := CheckCreativeTree([]rendering.HTMLASTNode{astEl("div", nil, astEl(tag, map[string]string{"class": "x"}))})
		item := checkItem(check, CheckElementRemoved)
		if item == nil || !reflect.DeepEqual(item.Detail, []string{tag}) || item.Count != 1 {
			t.Errorf("<%s> should be reported as removed, got %+v", tag, item)
		}
	}

	// SVG: only svg and path survive.
	check := CheckCreativeTree([]rendering.HTMLASTNode{
		astEl("svg", map[string]string{"viewBox": "0 0 1 1"}, astEl("path", map[string]string{"d": "M0 0"}), astEl("circle", nil), astEl("rect", nil)),
	})
	if item := checkItem(check, CheckElementRemoved); item == nil || !reflect.DeepEqual(item.Detail, []string{"circle", "rect"}) {
		t.Errorf("SVG shapes other than path are removed, got %+v", item)
	}
}

func TestCreativeCheckEditorRules(t *testing.T) {
	clean := []rendering.HTMLASTNode{
		astEl("section", map[string]string{"class": "w-full"},
			astEl("div", nil,
				astEl("h2", nil, astText("Title"), astEl("span", nil, astText(" accent"))),
				astEl("p", nil, astText("Copy "), astEl("strong", nil, astText("bold"))),
				astEl("ul", nil, astEl("li", nil, astText("One"))),
				astEl("a", map[string]string{"href": "/about"}, astText("About us")),
				astEl("button", map[string]string{"data-callback": "(goto (home))"}, astText("Go")),
				astEl("img", map[string]string{"src": "/static.jpg", "alt": "A view"}),
				astText("  \n "),
			)),
	}
	if check := CheckCreativeTree(clean); len(check.Items) != 0 {
		t.Fatalf("a pane that follows the rules has nothing to report, got %+v", check.Items)
	}

	// Text outside a heading, paragraph or list item. A link's or button's label
	// is not counted.
	loose := CheckCreativeTree([]rendering.HTMLASTNode{
		astEl("div", nil, astText("Loose"), astEl("span", nil, astText("Also loose")), astEl("a", map[string]string{"href": "/x"}, astText("A label"))),
	})
	if item := checkItem(loose, CheckTextNotEditable); item == nil || item.Count != 2 {
		t.Errorf("two loose texts expected, got %+v", loose.Items)
	}

	// A link, button or image inside an editable element is nothing to report:
	// since 2.17.0 the editor gives it a handle there too.
	inside := CheckCreativeTree([]rendering.HTMLASTNode{
		astEl("p", nil, astText("See "), astEl("a", map[string]string{"href": "/x"}, astText("this"))),
		astEl("li", nil, astEl("button", map[string]string{"data-callback": "(goto (home))"}, astText("Go"))),
		astEl("h2", nil, astEl("span", nil, astEl("img", map[string]string{"src": "/static.jpg"}))),
	})
	if len(inside.Items) != 0 {
		t.Errorf("nothing to report for links inside text, got %+v", inside.Items)
	}

	// A link with no destination: reported as unset, not as a removed element.
	unset := CheckCreativeTree([]rendering.HTMLASTNode{
		astEl("div", nil,
			astEl("a", map[string]string{"href": "#"}, astText("One")),
			astEl("a", map[string]string{"href": "#", "class": "btn"}, astText("Two")),
			astEl("a", nil, astText("Three")),
			astEl("a", map[string]string{"href": "#", "data-callback": "(goto (home))"}, astText("Has an action")),
		),
	})
	if item := checkItem(unset, CheckLinkUnset); item == nil || item.Count != 3 {
		t.Errorf("three unset links expected, got %+v", unset.Items)
	}
	if item := checkItem(unset, CheckElementRemoved); item != nil {
		t.Errorf("an unset link is not a removed element, got %+v", item)
	}

	// A destination the policy does not serve leaves the link unset too. A real
	// destination is kept.
	stripped := CheckCreativeTree([]rendering.HTMLASTNode{
		astEl("div", nil,
			astEl("a", map[string]string{"href": "javascript:alert(1)"}, astText("Bad")),
			astEl("a", map[string]string{"href": "tel:+14165550100"}, astText("Call")),
			astEl("a", map[string]string{"href": "https://example.com/a?b=1&c=2"}, astText("Out")),
			astEl("a", map[string]string{"href": "mailto:a@example.com"}, astText("Mail")),
			astEl("a", map[string]string{"href": "#pricing"}, astText("Jump")),
		),
	})
	// A phone link is served since 2.17.0.
	if item := checkItem(stripped, CheckLinkUnset); item == nil || item.Count != 1 {
		t.Errorf("one link loses its destination, got %+v", stripped.Items)
	}

	// Text inside svg, script and style is not page text.
	hidden := CheckCreativeTree([]rendering.HTMLASTNode{astEl("div", nil, astEl("svg", nil, astEl("title", nil, astText("Icon"))))})
	if item := checkItem(hidden, CheckTextNotEditable); item != nil {
		t.Errorf("text inside an svg is not loose text, got %+v", item)
	}
}

// Since 2.17.0 the browser's text repair puts a paragraph inside a loose strong,
// em or small, around its words, so that the element keeps its place. That
// paragraph is served, and its text is editable.
func TestCreativeCheckParagraphInsideMarkup(t *testing.T) {
	tree := []rendering.HTMLASTNode{astEl("div", map[string]string{"class": "grid"},
		astEl("strong", map[string]string{"class": "x"}, astEl("p", map[string]string{"class": "inline"}, astText("Name"))),
		astEl("small", nil, astEl("p", map[string]string{"class": "inline"}, astText("Role"))),
	)}
	if check := CheckCreativeTree(tree); len(check.Items) != 0 {
		t.Fatalf("nothing to report, got %+v", check.Items)
	}
	renderer := &HastRenderer{}
	served := renderer.policy().Sanitize(renderer.renderBody(tree))
	if want := `<div class="grid"><strong class="x"><p class="inline">Name</p></strong><small><p class="inline">Role</p></small></div>`; served != want {
		t.Fatalf("served %s, want %s", served, want)
	}
}

// The check and the renderer agree on what is editable.
func TestCreativeCheckUsesTheRenderersEditableRule(t *testing.T) {
	for _, tag := range []string{"h1", "h2", "h3", "h4", "h5", "h6", "p", "li"} {
		if !isEditableTag(tag) {
			t.Fatalf("%s is editable", tag)
		}
		check := CheckCreativeTree([]rendering.HTMLASTNode{astEl(tag, nil, astText("x"))})
		if item := checkItem(check, CheckTextNotEditable); item != nil {
			t.Errorf("text in <%s> is editable, got %+v", tag, item)
		}
	}
	for _, tag := range []string{"div", "span", "blockquote", "figcaption", "td"} {
		check := CheckCreativeTree([]rendering.HTMLASTNode{astEl(tag, nil, astText("x"))})
		if item := checkItem(check, CheckTextNotEditable); item == nil {
			t.Errorf("text directly in <%s> is not editable", tag)
		}
	}
}

// The browser's tree builder stores exactly what this policy keeps of an icon:
// viewBox on the svg, d and fill on a path. If the policy changes, that list
// (SVG_ATTRIBUTES in htmlAst.ts) changes with it.
func TestServedIconKeepsItsDrawing(t *testing.T) {
	renderer := &HastRenderer{}
	served := renderer.policy().Sanitize(renderer.renderBody([]rendering.HTMLASTNode{
		astEl("svg", map[string]string{"viewBox": "0 0 24 24", "fill": "none", "stroke": "currentColor", "class": "h-6 w-6"},
			astEl("path", map[string]string{"d": "M1 1h2", "fill": "#f59e0b", "stroke-linecap": "round"})),
	}))
	for _, kept := range []string{`viewbox="0 0 24 24"`, `fill="none"`, `class="h-6 w-6"`, `d="M1 1h2"`, `fill="#f59e0b"`} {
		if !strings.Contains(served, kept) {
			t.Errorf("the served icon should keep %s, got %s", kept, served)
		}
	}
	if strings.Contains(served, "stroke") {
		t.Errorf("stroke attributes are not served, which is why ingest turns them into classes: %s", served)
	}
}
