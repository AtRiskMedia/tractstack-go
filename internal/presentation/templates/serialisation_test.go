package templates

import (
	"strings"
	"testing"
)

func bgImage(extra map[string]any) map[string]any {
	node := map[string]any{"id": "bg", "parentId": testPaneID, "nodeType": "BgPane", "type": "background-image", "src": "/media/images/b.webp"}
	for key, value := range extra {
		node[key] = value
	}
	return node
}

func heading(tag string) map[string]any {
	return map[string]any{"id": "h", "parentId": "md", "nodeType": "TagElement", "tagName": tag}
}

func TestBgPaneHiddenViewport(t *testing.T) {
	cases := []struct {
		name  string
		extra map[string]any
		want  string
	}{
		{"no flags", nil, `top-0 left-0 block"`},
		{"mobile", map[string]any{"hiddenViewportMobile": true}, `top-0 left-0 hidden xs:hidden md:block"`},
		{"tablet", map[string]any{"hiddenViewportTablet": true}, `top-0 left-0 block md:hidden xl:block"`},
		{"desktop", map[string]any{"hiddenViewportDesktop": true}, `top-0 left-0 block xl:hidden"`},
		{"all", map[string]any{"hiddenViewportMobile": true, "hiddenViewportTablet": true, "hiddenViewportDesktop": true}, `top-0 left-0 hidden xs:hidden md:hidden xl:hidden"`},
		{"artpack", map[string]any{"type": "artpack-image", "hiddenViewportMobile": true}, `top-0 left-0 hidden xs:hidden md:block"`},
	}
	for _, c := range cases {
		html, _ := renderPane(t, markdown("md"), bgImage(c.extra))
		if !strings.Contains(html, c.want) {
			t.Errorf("%s: want %s in %s", c.name, c.want, html)
		}
	}

	html, _ := renderPane(t, markdown("md"), bgImage(map[string]any{"position": "left", "hiddenViewportMobile": true}))
	if !strings.Contains(html, `class="w-full h-full hidden xs:hidden md:block"`) {
		t.Errorf("side image: hide classes missing in %s", html)
	}
}

func TestBgPaneObjectFit(t *testing.T) {
	cases := []struct {
		fit, background, image string
	}{
		{"", "background-size:cover;", `style="object-fit:cover"`},
		{"cover", "background-size:cover;", `style="object-fit:cover"`},
		{"contain", "background-size:contain;", `style="object-fit:contain"`},
		{"fill", "background-size:100% 100%;", `style="object-fit:fill"`},
		{"cover;position:fixed", "background-size:cover;", `style="object-fit:cover"`},
	}
	for _, c := range cases {
		extra := map[string]any{}
		if c.fit != "" {
			extra["objectFit"] = c.fit
		}
		html, _ := renderPane(t, markdown("md"), bgImage(extra))
		if !strings.Contains(html, c.background) {
			t.Errorf("background %q: want %s in %s", c.fit, c.background, html)
		}
		extra["position"] = "left"
		html, _ = renderPane(t, markdown("md"), bgImage(extra))
		if !strings.Contains(html, c.image) {
			t.Errorf("side image %q: want %s in %s", c.fit, c.image, html)
		}
	}
}

func TestVisualBreakHiddenViewport(t *testing.T) {
	shape := map[string]any{"collection": "kCz", "image": "cut1", "svgFill": "#fff"}
	node := func(extra map[string]any) map[string]any {
		n := map[string]any{"id": "vb", "parentId": testPaneID, "nodeType": "BgPane", "type": "visual-break", "breakMobile": shape, "breakTablet": shape, "breakDesktop": shape}
		for key, value := range extra {
			n[key] = value
		}
		return n
	}
	html, _ := renderPane(t, markdown("md"), node(nil))
	for _, viewport := range []string{"mobile", "tablet", "desktop"} {
		if !strings.Contains(html, `id="svg__`+viewport+`-kCzcut1"`) {
			t.Fatalf("no flags: %s shape missing in %s", viewport, html)
		}
	}
	html, _ = renderPane(t, markdown("md"), node(map[string]any{"hiddenViewportMobile": true}))
	if strings.Contains(html, `id="svg__mobile-kCzcut1"`) {
		t.Errorf("hidden on mobile, but the mobile shape is rendered: %s", html)
	}
	for _, viewport := range []string{"tablet", "desktop"} {
		if !strings.Contains(html, `id="svg__`+viewport+`-kCzcut1"`) {
			t.Errorf("hidden on mobile only: %s shape missing in %s", viewport, html)
		}
	}
}

func TestBasicTagHeadings(t *testing.T) {
	cases := map[string]string{
		"h1": `<h2 id="h">Hello</h2>`,
		"h2": `<h2 id="h">Hello</h2>`,
		"h4": `<h4 id="h">Hello</h4>`,
		"h5": `<h5 id="h">Hello</h5>`,
		"h6": `<h6 id="h">Hello</h6>`,
	}
	for tag, want := range cases {
		html, _ := renderPane(t, markdown("md"), heading(tag), text("t", "h", "Hello"))
		if !strings.Contains(html, want) {
			t.Errorf("%s: want %s in %s", tag, want, html)
		}
		if strings.Contains(html, "<h1") {
			t.Errorf("%s: a pane rendered an h1: %s", tag, html)
		}
	}
}

func TestImpressionNodeRendersNothing(t *testing.T) {
	html, _ := renderPane(t, markdown("md"),
		map[string]any{"id": "imp", "parentId": testPaneID, "nodeType": "Impression", "tagName": "impression", "title": "T", "body": "B", "buttonText": "Go", "actionsLisp": "(goto (home))"})
	for _, leak := range []string{">T<", ">B<", "goto"} {
		if strings.Contains(html, leak) {
			t.Errorf("impression text %q is in the pane HTML: %s", leak, html)
		}
	}
}
