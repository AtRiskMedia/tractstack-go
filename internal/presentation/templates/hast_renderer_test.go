package templates

import (
	"strings"
	"testing"

	"github.com/AtRiskMedia/tractstack-go/internal/domain/entities/rendering"
)

// renderLive renders a creative-pane tree as the public site does (not editor preview).
func renderLive(css string, nodes ...rendering.HTMLASTNode) string {
	hr := &HastRenderer{ctx: &rendering.RenderContext{ContainingPaneID: "pane1"}}
	return hr.Render(&rendering.HTMLAST{Tree: nodes, CSS: css})
}

func TestHastRendererDropsAuthoredEventHandlers(t *testing.T) {
	html := renderLive("", rendering.HTMLASTNode{Tag: "p", Attrs: map[string]string{
		"onclick":     "alert(1)",
		"OnMouseOver": "alert(2)",
		"hx-post":     "/api/v1/state",
		"class":       "kept",
	}})
	for _, banned := range []string{"alert", "hx-post", "onclick", "onmouseover"} {
		if strings.Contains(strings.ToLower(html), strings.ToLower(banned)) {
			t.Fatalf("%q survived: %s", banned, html)
		}
	}
	if !strings.Contains(html, `class="kept"`) {
		t.Fatalf("plain attribute lost: %s", html)
	}
}

func TestHastRendererKeepsGeneratedOnclick(t *testing.T) {
	button := renderLive("", rendering.HTMLASTNode{Tag: "button", Attrs: map[string]string{
		"data-callback": `(goto (storyFragment "about"))`,
	}})
	link := renderLive("", rendering.HTMLASTNode{Tag: "a", Attrs: map[string]string{
		"href": "/about", "data-callback": "about",
	}})
	if !strings.Contains(button, "onclick=") && !strings.Contains(button, "hx-post=") {
		t.Fatalf("button lost its generated action: %s", button)
	}
	if !strings.Contains(link, `hx-post="/api/v1/state"`) || !strings.Contains(link, "hx-vals=") {
		t.Fatalf("link lost its generated click tracking: %s", link)
	}
}

func TestHastRendererEscapesHxValsQuote(t *testing.T) {
	html := renderLive("", rendering.HTMLASTNode{Tag: "a", Attrs: map[string]string{
		"href": "/x", "data-callback": `x' onclick='alert(4)`,
	}})
	// The quote stays escaped text inside the value; no onclick attribute appears.
	if strings.Contains(html, ` onclick="`) {
		t.Fatalf("data-callback broke out of hx-vals: %s", html)
	}
}

func TestHastRendererEscapesDataAstID(t *testing.T) {
	hr := &HastRenderer{ctx: &rendering.RenderContext{ContainingPaneID: "pane1", IsEditorPreview: true}}
	html := hr.Render(&rendering.HTMLAST{Tree: []rendering.HTMLASTNode{
		{Tag: "p", ID: `x" onclick="alert(6)`},
	}})
	if strings.Contains(html, `onclick="alert(6)`) {
		t.Fatalf("node id broke out of data-ast-id: %s", html)
	}
}

func TestHastRendererEscapesStyleClose(t *testing.T) {
	html := renderLive("p{color:red}</style><script>alert(5)</script>", rendering.HTMLASTNode{Tag: "p"})
	// The only end tag is the renderer's own, right before the body; the script text
	// stays inside the style element.
	if strings.Count(html, "</style>") != 1 || !strings.Contains(html, "</style><p>") {
		t.Fatalf("pane CSS closed its style element: %s", html)
	}
	if !strings.Contains(html, "p{color:red}") {
		t.Fatalf("CSS lost: %s", html)
	}
}

func TestHastRendererRejectsBadNames(t *testing.T) {
	badAttr := renderLive("", rendering.HTMLASTNode{Tag: "p", Attrs: map[string]string{
		`class" onclick="alert(1)//`: "v",
	}})
	badTag := renderLive("", rendering.HTMLASTNode{Tag: `p onclick="alert(2)"`, Children: []rendering.HTMLASTNode{
		{Tag: "text", Text: "hidden"},
	}})
	for _, html := range []string{badAttr, badTag} {
		if strings.Contains(html, "onclick") || strings.Contains(html, "alert") {
			t.Fatalf("bad name broke out: %s", html)
		}
	}
	if strings.Contains(badTag, "hidden") {
		t.Fatalf("subtree of a bad tag rendered: %s", badTag)
	}
	good := renderLive("", rendering.HTMLASTNode{Tag: "h2", Attrs: map[string]string{"data-callback": "x", "class": "c"},
		Children: []rendering.HTMLASTNode{{Tag: "text", Text: "Title"}}})
	if !strings.Contains(good, "<h2") || !strings.Contains(good, "Title") {
		t.Fatalf("plain element lost: %s", good)
	}
}
