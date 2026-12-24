package templates

import (
	"testing"

	"github.com/AtRiskMedia/tractstack-go/internal/domain/entities/rendering"
)

// The same cases as the editor's test of isPaneColour
// (astro-tractstack tests/standardParser.test.ts, "pane colour").
func TestIsPaneColour(t *testing.T) {
	for _, colour := range []string{
		"#fff", "#ffff", "#0d1117", "#0d1117cc", "rgb(0, 0, 0)", "rgba(0,0,0,0.5)",
		"hsl(210 40% 96% / 0.5)", "var(--brand-1)", "white", "transparent",
	} {
		if !IsPaneColour(colour) {
			t.Errorf("%q is a colour", colour)
		}
	}
	for _, colour := range []string{
		"", "red; position: fixed", "#12", "url(x)", "rgb(0,0,0); color: red",
		"expression(alert(1))", "var(--a); b",
	} {
		if IsPaneColour(colour) {
			t.Errorf("%q is more than a colour", colour)
		}
	}
}

func TestPaneBackgroundIsServedOnlyWhenItIsAColour(t *testing.T) {
	style := func(colour string) string {
		ctx := &rendering.RenderContext{AllNodes: map[string]*rendering.NodeRenderData{
			"pane": {ID: "pane", NodeType: "Pane", PaneData: &rendering.PaneRenderData{BgColour: &colour}},
		}}
		return NewCSSProcessorImpl(ctx).GetNodeStringStyles("pane")
	}
	if got := style(" #0d1117 "); got != "background-color: #0d1117" {
		t.Errorf("a colour is served trimmed, got %q", got)
	}
	if got := style("red; position: fixed; inset: 0"); got != "" {
		t.Errorf("anything more than a colour is not served, got %q", got)
	}
}
