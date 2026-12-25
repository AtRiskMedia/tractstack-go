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
	// The only end tag is the renderer's own, right before the pane's wrapper; the
	// script text stays inside the style element.
	wrapper := `<div class="` + ScopeClass(ScopeToken("pane1")) + `">`
	if strings.Count(html, "</style>") != 1 || !strings.Contains(html, "</style>"+wrapper+"<p>") {
		t.Fatalf("pane CSS closed its style element: %s", html)
	}
	if !strings.Contains(html, "p{color:red}") {
		t.Fatalf("CSS lost: %s", html)
	}
}

// A pane's CSS is served for that pane alone: rewritten for a wrapper only it has.
func TestHastRendererScopesPaneCSS(t *testing.T) {
	render := func(paneID, css string) string {
		hr := &HastRenderer{ctx: &rendering.RenderContext{ContainingPaneID: paneID}}
		return hr.Render(&rendering.HTMLAST{CSS: css, Tree: []rendering.HTMLASTNode{
			{Tag: "h2", Attrs: map[string]string{"class": "t8k-a t8k-b"}},
		}})
	}
	css := ".t8k-a{font-size:2.25rem}@media (min-width: 1367px){.t8k-b{font-size:3.75rem}}h2{color:red}@keyframes glow{to{opacity:1}}.t8k-a{animation:glow 1s}"
	first, second := render("01KWJR57YTPCTDR03HYBB73A5K", css), render("01KWJT4FR01R68MT1XNNB4BY5C", css)

	one, two := ScopeClass(ScopeToken("01KWJR57YTPCTDR03HYBB73A5K")), ScopeClass(ScopeToken("01KWJT4FR01R68MT1XNNB4BY5C"))
	if one == two {
		t.Fatal("two panes share a wrapper class")
	}
	for _, want := range []string{
		"." + one + " .t8k-a{font-size:2.25rem}",
		"@media (min-width: 1367px){." + one + " .t8k-b{font-size:3.75rem}}",
		"." + one + " h2{color:red}",
		"@keyframes glow-" + ScopeToken("01KWJR57YTPCTDR03HYBB73A5K") + "{",
		"animation:glow-" + ScopeToken("01KWJR57YTPCTDR03HYBB73A5K") + " 1s",
		`</style><div class="` + one + `"><h2 class="t8k-a t8k-b"></h2></div>`,
	} {
		if !strings.Contains(first, want) {
			t.Errorf("first pane lacks %q in %s", want, first)
		}
	}
	// Nothing of one pane's CSS can match inside the other.
	if strings.Contains(first, two) || strings.Contains(second, one) {
		t.Errorf("a pane's output names the other pane's wrapper")
	}
	// No rule is left that reaches outside the wrapper.
	for _, leak := range []string{"}h2{", "<style>.t8k-a{", "@keyframes glow{", "animation:glow 1s"} {
		if strings.Contains(first, leak) {
			t.Errorf("unscoped CSS left in the output: %q", leak)
		}
	}
}

func TestHastRendererServesUnreadableCSSAsStored(t *testing.T) {
	css := ".t8k-a{color:red" // never closed
	html := renderLive(css, rendering.HTMLASTNode{Tag: "p"})
	if html != "<style>"+css+"</style><p></p>" {
		t.Fatalf("a pane whose CSS cannot be read is served as before, with no wrapper: %s", html)
	}
}

func TestHastRendererWrapsOnlyWhenItWritesCSS(t *testing.T) {
	if html := renderLive("", rendering.HTMLASTNode{Tag: "p"}); html != "<p></p>" {
		t.Errorf("a pane with no CSS gets no wrapper: %s", html)
	}
	// The editor mounts and scopes the CSS itself; its preview carries neither.
	hr := &HastRenderer{ctx: &rendering.RenderContext{ContainingPaneID: "pane1", IsEditorPreview: true}}
	html := hr.Render(&rendering.HTMLAST{CSS: ".a{top:0}", Tree: []rendering.HTMLASTNode{{Tag: "p"}}})
	if strings.Contains(html, "<style>") || strings.Contains(html, "t8ks-") {
		t.Errorf("the editor preview carries no style and no wrapper: %s", html)
	}
	// The check reads the tree through the policy alone and is not wrapped.
	if check := CheckCreativeTree([]rendering.HTMLASTNode{{Tag: "form"}}); len(check.Items) != 1 || check.Items[0].Count != 1 {
		t.Errorf("the check counts what it counted before: %+v", check.Items)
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

func TestHastRendererKeepsAriaAndRole(t *testing.T) {
	html := renderLive("", rendering.HTMLASTNode{Tag: "div", Attrs: map[string]string{
		"aria-label":      "Opening hours: Mon–Fri & Sat?",
		"aria-labelledby": "hours-title",
		"aria-hidden":     "false",
		"role":            "region",
	}})
	for _, want := range []string{
		`aria-label="Opening hours: Mon–Fri &amp; Sat?"`,
		`aria-labelledby="hours-title"`,
		`aria-hidden="false"`,
		`role="region"`,
	} {
		if !strings.Contains(html, want) {
			t.Fatalf("%s lost: %s", want, html)
		}
	}

	unknown := renderLive("", rendering.HTMLASTNode{Tag: "div", Attrs: map[string]string{
		"aria-madeup": "x", "role": "region<script>", "class": "c",
	}})
	if strings.Contains(unknown, "aria-madeup") || strings.Contains(unknown, "role=") {
		t.Fatalf("an unknown aria attribute or a role that is not plain tokens survived: %s", unknown)
	}
}

func TestHastRendererKeepsExternalLinkLabel(t *testing.T) {
	html := renderLive("", rendering.HTMLASTNode{Tag: "a", Attrs: map[string]string{
		"href": "https://example.org/", "data-external": "true",
	}, Children: []rendering.HTMLASTNode{{Tag: "text", Text: "Example"}}})
	if !strings.Contains(html, `<span class="ml-1" aria-label="external link">↗</span>`) {
		t.Fatalf("the external-link label lost its aria-label: %s", html)
	}
}

func TestHastRendererKeepsFreeTextAlt(t *testing.T) {
	for alt, want := range map[string]string{
		"Q&A: how we work?":    `alt="Q&amp;A: how we work?"`,
		"Before – after":       `alt="Before – after"`,
		"Team offsite, 2026":   `alt="Team offsite, 2026"`,
		`"quoted" <b>bold</b>`: `alt="&#34;quoted&#34; &lt;b&gt;bold&lt;/b&gt;"`,
		"":                     `alt=""`,
	} {
		html := renderLive("", rendering.HTMLASTNode{Tag: "img", Attrs: map[string]string{"src": "/a.webp", "alt": alt}})
		if !strings.Contains(html, want) || !strings.Contains(html, `src="/a.webp"`) {
			t.Fatalf("alt %q: want %s in %s", alt, want, html)
		}
		if strings.Contains(html, "<b>") {
			t.Fatalf("alt %q broke out of its attribute: %s", alt, html)
		}
	}
}

func TestHastRendererSrcset(t *testing.T) {
	kept := []string{
		"/media/images/2026-12/a_1920px.webp 1920w, /media/images/2026-12/a_1080px.webp 1080w, /media/images/2026-12/a_600px.webp 600w",
		"https://cdn.example.org/a.webp 1x, https://cdn.example.org/a@2x.webp 2x",
		"a.webp 1.5x, //cdn.example.org/b.webp",
		"HTTPS://cdn.example.org/a.webp 600w",
	}
	for _, srcset := range kept {
		html := renderLive("", rendering.HTMLASTNode{Tag: "img", Attrs: map[string]string{"src": "/a.webp", "srcset": srcset}})
		if !strings.Contains(html, `srcset="`+srcset+`"`) {
			t.Fatalf("srcset %q lost: %s", srcset, html)
		}
	}

	dropped := []string{
		"javascript:alert(1) 1x",
		"/a.webp 600w, javascript:alert(1) 1200w",
		"/a.webp 600w, JaVaScRiPt:alert(1)",
		"data:image/svg+xml;base64,PHN2Zz48L3N2Zz4= 1x",
		"/a.webp 600w, data:image/png;base64,AAAA 2x",
		"vbscript:x",
		"/a.webp 600w,",
		", javascript:alert(1)",
		"/a.webp 600w onerror=alert(1)",
		"/a.webp 600w 2x",
		"/a.webp six",
		"/a.webp 1x, java\tscript:alert(1)",
		"",
	}
	for _, srcset := range dropped {
		html := renderLive("", rendering.HTMLASTNode{Tag: "img", Attrs: map[string]string{"src": "/a.webp", "srcset": srcset}})
		if strings.Contains(html, "srcset") || !strings.Contains(html, `src="/a.webp"`) {
			t.Fatalf("srcset %q: want it dropped and the image kept: %s", srcset, html)
		}
	}

	upper := renderLive("", rendering.HTMLASTNode{Tag: "img", Attrs: map[string]string{"src": "/a.webp", "SRCSET": "javascript:alert(1) 1x"}})
	if strings.Contains(strings.ToLower(upper), "srcset") {
		t.Fatalf("an upper-case srcset skipped the check: %s", upper)
	}
	onOther := renderLive("", rendering.HTMLASTNode{Tag: "div", Attrs: map[string]string{"srcset": "/a.webp 1x", "class": "c"}})
	if strings.Contains(onOther, "srcset") {
		t.Fatalf("srcset survived on an element that is not an image: %s", onOther)
	}
}

func TestHastRendererNofollowOnlyOnExternalLinks(t *testing.T) {
	link := func(attrs map[string]string) string {
		return renderLive("", rendering.HTMLASTNode{Tag: "a", Attrs: attrs,
			Children: []rendering.HTMLASTNode{{Tag: "text", Text: "link"}}})
	}
	for _, href := range []string{"/about", "about", "#top", "?page=2", "mailto:hello@example.org", "tel:+14165550100"} {
		if html := link(map[string]string{"href": href}); strings.Contains(html, "rel=") || !strings.Contains(html, "href=") {
			t.Fatalf("link to %q: want its href and no rel: %s", href, html)
		}
	}
	for _, href := range []string{"https://example.org/", "http://example.org/x", "//example.org/x",
		`/\evil.com`, `\\evil.com`, "https:evil.com", "https:/evil.com", "HTTPS://evil.com", "evil.com/x"} {
		if html := link(map[string]string{"href": href}); !strings.Contains(html, `rel="nofollow"`) {
			t.Fatalf("link to %q: want rel nofollow: %s", href, html)
		}
	}
	if html := link(map[string]string{"href": "https://example.org/", "data-external": "true"}); !strings.Contains(html, `rel="nofollow noopener"`) || !strings.Contains(html, `target="_blank"`) {
		t.Fatalf("external link in a new tab: want nofollow and noopener: %s", html)
	}
	if html := link(map[string]string{"href": "/about", "rel": "nofollow"}); !strings.Contains(html, `rel="nofollow"`) {
		t.Fatalf("an authored rel on an internal link was lost: %s", html)
	}
	if html := link(map[string]string{"href": `/\evil.com`, "rel": "me"}); !strings.Contains(html, `rel="me nofollow"`) || strings.Count(html, "rel=") != 1 {
		t.Fatalf("an authored rel on a link off the site: want one rel with nofollow: %s", html)
	}
}

func TestHastRendererStillStripsScript(t *testing.T) {
	html := renderLive("",
		rendering.HTMLASTNode{Tag: "script", Children: []rendering.HTMLASTNode{{Tag: "text", Text: "alert(1)"}}},
		rendering.HTMLASTNode{Tag: "a", Attrs: map[string]string{"href": "javascript:alert(2)", "aria-label": "go"},
			Children: []rendering.HTMLASTNode{{Tag: "text", Text: "link"}}},
		rendering.HTMLASTNode{Tag: "img", Attrs: map[string]string{"src": "javascript:alert(3)", "alt": "x: y", "onerror": "alert(4)"}},
		rendering.HTMLASTNode{Tag: "button", Attrs: map[string]string{"onclick": "alert(5)", "hx-get": "/x", "hx-on:click": "alert(6)", "role": "button"},
			Children: []rendering.HTMLASTNode{{Tag: "text", Text: "press"}}},
		rendering.HTMLASTNode{Tag: "p", Children: []rendering.HTMLASTNode{{Tag: "text", Text: "<script>alert(7)</script>"}}},
	)
	for _, banned := range []string{"<script", "alert(1)", "javascript:", "onerror", "onclick", "hx-", "alert(4)", "alert(5)", "alert(6)"} {
		if strings.Contains(strings.ToLower(html), banned) {
			t.Fatalf("%q survived: %s", banned, html)
		}
	}
	for _, want := range []string{`aria-label="go"`, `alt="x: y"`, `role="button"`, "&lt;script&gt;alert(7)&lt;/script&gt;"} {
		if !strings.Contains(html, want) {
			t.Fatalf("%s lost: %s", want, html)
		}
	}
}

// In the editor every link carries a click guard. A link with a style of its own
// used to get a second style attribute, which the browser dropped, so that link
// was live in the editor. The guard is the last declaration of the one style.
func TestHastRendererGuardsEveryLinkInTheEditor(t *testing.T) {
	editor := &HastRenderer{ctx: &rendering.RenderContext{IsEditorPreview: true}}
	link := func(attrs map[string]string) string {
		return editor.Render(&rendering.HTMLAST{Tree: []rendering.HTMLASTNode{{Tag: "a", ID: "ast-a", Attrs: attrs,
			Children: []rendering.HTMLASTNode{{Tag: "text", Text: "link"}}}}})
	}
	guard := creative.EditorLinkGuard
	for _, c := range []struct{ own, want string }{
		{"", guard.Style},
		{"color: red;", "color: red; " + guard.Style},
		{"color: red", "color: red; " + guard.Style},
		{"  ", guard.Style},
	} {
		attrs := map[string]string{"href": "/about"}
		if c.own != "" {
			attrs["style"] = c.own
		}
		html := link(attrs)
		if strings.Count(html, "style=") != 1 || !strings.Contains(html, `style="`+c.want+`"`) {
			t.Errorf("own style %q: want one style attribute %q, got %s", c.own, c.want, html)
		}
		if !strings.Contains(html, `onclick="`+guard.Onclick+`"`) {
			t.Errorf("own style %q: the link has no onclick guard: %s", c.own, html)
		}
	}
	// A visitor's page has no guard.
	live := renderLive("", rendering.HTMLASTNode{Tag: "a", ID: "ast-a", Attrs: map[string]string{"href": "/about", "style": "color: red;"},
		Children: []rendering.HTMLASTNode{{Tag: "text", Text: "link"}}})
	if strings.Contains(live, "pointer-events") || strings.Contains(live, "onclick") {
		t.Errorf("the live page carries the editor's guard: %s", live)
	}
}
