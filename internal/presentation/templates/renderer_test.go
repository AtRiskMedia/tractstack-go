package templates

import (
	"fmt"
	"strings"
	"testing"

	"github.com/AtRiskMedia/tractstack-go/internal/domain/entities/content"
	"github.com/AtRiskMedia/tractstack-go/internal/domain/entities/rendering"
)

const testPaneID = "pane1"

func paragraph(id, parentID string) map[string]any {
	return map[string]any{"id": id, "nodeType": "TagElement", "tagName": "p", "parentId": parentID}
}

func text(id, parentID, copy string) map[string]any {
	return map[string]any{"id": id, "nodeType": "TagElement", "tagName": "text", "parentId": parentID, "copy": copy}
}

func markdown(id string) map[string]any {
	return map[string]any{"id": id, "nodeType": "Markdown", "parentId": testPaneID}
}

func parsePane(t *testing.T, nodes ...map[string]any) (map[string]*rendering.NodeRenderData, map[string][]string, []TreeCut) {
	t.Helper()
	payload := make([]any, len(nodes))
	for i, n := range nodes {
		payload[i] = n
	}
	nodesData, parentChildMap, cuts, err := ExtractNodesFromPane(&content.PaneNode{
		ID:             testPaneID,
		OptionsPayload: map[string]any{"nodes": payload},
	})
	if err != nil {
		t.Fatal(err)
	}
	return nodesData, parentChildMap, cuts
}

// renderTree renders the pane as the fragment service does: the synthetic Pane node is
// put into the parsed nodes under the pane id.
func renderTree(nodesData map[string]*rendering.NodeRenderData, parentChildMap map[string][]string) (string, []TreeCut) {
	nodesData[testPaneID] = &rendering.NodeRenderData{
		ID:       testPaneID,
		NodeType: "Pane",
		PaneData: &rendering.PaneRenderData{Title: "Test", Slug: "test"},
	}
	generator := NewGenerator(&rendering.RenderContext{
		AllNodes:         nodesData,
		ParentNodes:      parentChildMap,
		TenantID:         "default",
		ContainingPaneID: testPaneID,
	})
	html := generator.RenderPaneFragment(testPaneID)
	return html, generator.Cuts()
}

func renderPane(t *testing.T, nodes ...map[string]any) (string, []TreeCut) {
	t.Helper()
	nodesData, parentChildMap, _ := parsePane(t, nodes...)
	return renderTree(nodesData, parentChildMap)
}

func hasCut(cuts []TreeCut, nodeID, reason string) bool {
	for _, cut := range cuts {
		if cut.NodeID == nodeID && strings.Contains(cut.Reason, reason) {
			return true
		}
	}
	return false
}

func TestExtractNodesFromPaneDropsSelfParent(t *testing.T) {
	_, parentChildMap, cuts := parsePane(t, markdown("md"), paragraph("x", "x"))
	for parent, children := range parentChildMap {
		for _, child := range children {
			if child == "x" {
				t.Fatalf("self-parented node listed under %q", parent)
			}
		}
	}
	if !hasCut(cuts, "x", "its own parent") {
		t.Fatalf("self-parent not reported: %+v", cuts)
	}
}

func TestExtractNodesFromPaneKeepsOneParentPerID(t *testing.T) {
	// "x" appears under the markdown twice and as its own copy's child; the last copy
	// (parent "md") is kept, and "x" sits in exactly one list, once.
	nodesData, parentChildMap, cuts := parsePane(t,
		markdown("md"),
		paragraph("x", "md"),
		paragraph("x", "x"),
		paragraph("y", "md"),
		paragraph("x", "md"),
	)
	if nodesData["x"].ParentID != "md" {
		t.Fatalf("kept copy has parent %q, want md", nodesData["x"].ParentID)
	}
	count := 0
	for _, children := range parentChildMap {
		for _, child := range children {
			if child == "x" {
				count++
			}
		}
	}
	if count != 1 {
		t.Fatalf("x listed %d times, want 1: %v", count, parentChildMap)
	}
	if got := strings.Join(parentChildMap["md"], ","); got != "y,x" {
		t.Fatalf("md children = %s, want y,x", got)
	}
	if !hasCut(cuts, "x", "duplicate id") {
		t.Fatalf("duplicate not reported: %+v", cuts)
	}
}

func TestExtractNodesFromPaneKeepsOrderWithoutDuplicates(t *testing.T) {
	_, parentChildMap, cuts := parsePane(t, markdown("md"), paragraph("a", "md"), paragraph("b", "md"), paragraph("c", "md"))
	if got := strings.Join(parentChildMap["md"], ","); got != "a,b,c" {
		t.Fatalf("md children = %s, want a,b,c", got)
	}
	if len(cuts) != 0 {
		t.Fatalf("unexpected cuts: %+v", cuts)
	}
}

func TestExtractNodesFromPaneDropsPaneIDEntry(t *testing.T) {
	nodesData, parentChildMap, cuts := parsePane(t, paragraph(testPaneID, testPaneID), markdown("md"))
	if _, kept := nodesData[testPaneID]; kept {
		t.Fatal("entry with the pane's id kept")
	}
	if got := strings.Join(parentChildMap[testPaneID], ","); got != "md" {
		t.Fatalf("pane children = %s, want md", got)
	}
	if !hasCut(cuts, testPaneID, "pane's own id") {
		t.Fatalf("pane-id entry not reported: %+v", cuts)
	}
}

func TestExtractNodesFromPaneTruncatesParentCSS(t *testing.T) {
	node := markdown("md")
	parentCSS := make([]any, 1000)
	for i := range parentCSS {
		parentCSS[i] = "p-1"
	}
	node["parentCss"] = parentCSS
	nodesData, _, cuts := parsePane(t, node)
	if got := len(nodesData["md"].ParentCSS); got != MaxParentCSS {
		t.Fatalf("parentCss kept %d entries, want %d", got, MaxParentCSS)
	}
	if !hasCut(cuts, "md", "parentCss") {
		t.Fatalf("truncation not reported: %+v", cuts)
	}
}

// cyclicTree is pane -> md -> [a, sibling]; a -> b -> a. The parser never builds such a
// tree, so the child lists are set by hand to reach the render guard itself.
func cyclicTree(t *testing.T, cycle ...string) (map[string]*rendering.NodeRenderData, map[string][]string) {
	t.Helper()
	nodes := []map[string]any{markdown("md"), text("sibling", "md", "still here")}
	for _, id := range cycle {
		nodes = append(nodes, paragraph(id, "md"))
	}
	nodesData, _, _ := parsePane(t, nodes...)
	parentChildMap := map[string][]string{
		testPaneID: {"md"},
		"md":       {cycle[0], "sibling"},
	}
	for i, id := range cycle {
		parentChildMap[id] = []string{cycle[(i+1)%len(cycle)]}
	}
	return nodesData, parentChildMap
}

func TestRenderNodeCutsTwoCycle(t *testing.T) {
	html, cuts := renderTree(cyclicTree(t, "a", "b"))
	if !hasCut(cuts, "a", "own ancestor") {
		t.Fatalf("cycle not cut: %+v", cuts)
	}
	if !strings.Contains(html, "still here") {
		t.Fatalf("sibling lost: %s", html)
	}
}

func TestRenderNodeCutsThreeCycle(t *testing.T) {
	_, cuts := renderTree(cyclicTree(t, "a", "b", "c"))
	if !hasCut(cuts, "a", "own ancestor") {
		t.Fatalf("cycle not cut: %+v", cuts)
	}
}

func TestRenderNodeKeepsNonCyclicSiblings(t *testing.T) {
	nodesData, parentChildMap := cyclicTree(t, "a", "b")
	nodesData["leaf"] = &rendering.NodeRenderData{ID: "leaf", NodeType: "TagElement", TagName: strPtr("text"), Copy: strPtr("inside b"), ParentID: "b"}
	parentChildMap["b"] = append(parentChildMap["b"], "leaf")
	html, _ := renderTree(nodesData, parentChildMap)
	for _, want := range []string{"still here", "inside b"} {
		if !strings.Contains(html, want) {
			t.Fatalf("%q missing from %s", want, html)
		}
	}
}

func TestRenderNodeStopsAtDepthCeiling(t *testing.T) {
	nodes := []map[string]any{markdown("md")}
	parent := "md"
	for i := 0; i < 10000; i++ {
		id := fmt.Sprintf("n%d", i)
		nodes = append(nodes, paragraph(id, parent))
		parent = id
	}
	html, cuts := renderPane(t, nodes...)
	if len(cuts) != 1 || !strings.Contains(cuts[0].Reason, "deeper than") {
		t.Fatalf("want one depth cut, got %+v", cuts)
	}
	if strings.Count(html, "<p") > MaxRenderDepth {
		t.Fatalf("rendered %d paragraphs, more than the depth ceiling", strings.Count(html, "<p"))
	}
}

// TestRenderNodeFanInIsLinear builds A02-5's shape: two ids per level, each listed under
// both ids of the level above through duplicated entries. Before the parser kept one
// parent per id this rendered 2^levels times.
func TestRenderNodeFanInIsLinear(t *testing.T) {
	nodes := []map[string]any{markdown("md")}
	above := []string{"md"}
	levels := 0
	for len(nodes) < 122 {
		level := []string{fmt.Sprintf("l%da", levels), fmt.Sprintf("l%db", levels)}
		for _, id := range level {
			for _, parent := range above {
				nodes = append(nodes, paragraph(id, parent))
			}
		}
		above = level
		levels++
	}
	nodes = append(nodes, text("leaf", above[0], "leaf"))
	html, _ := renderPane(t, nodes...)
	if renders := strings.Count(html, "<p"); renders > 2*levels {
		t.Fatalf("%d paragraph renders for %d levels: not linear", renders, levels)
	}
	if len(html) > 100000 {
		t.Fatalf("output is %d bytes", len(html))
	}
}

// TestRenderNodeRendersSharedBgForEachMarkdown keeps the reason the guard is on-path
// only: a left/right background renders once inside every Markdown of the pane.
func TestRenderNodeRendersSharedBgForEachMarkdown(t *testing.T) {
	html, cuts := renderPane(t,
		map[string]any{"id": "bg", "nodeType": "BgPane", "parentId": testPaneID, "type": "background-image", "position": "left", "src": "/media/shared-bg.webp"},
		markdown("md1"), text("t1", "md1", "first"),
		markdown("md2"), text("t2", "md2", "second"),
	)
	if got := strings.Count(html, "shared-bg.webp"); got != 2 {
		t.Fatalf("background rendered %d times, want 2: %s", got, html)
	}
	if len(cuts) != 0 {
		t.Fatalf("unexpected cuts: %+v", cuts)
	}
}

func TestMarkdownRenderBoundsParentCSS(t *testing.T) {
	node := markdown("md")
	parentCSS := make([]any, 100000)
	for i := range parentCSS {
		parentCSS[i] = "p-1"
	}
	node["parentCss"] = parentCSS
	html, _ := renderPane(t, node, text("t", "md", "body"))
	if got := strings.Count(html, `class="p-1`); got != MaxParentCSS {
		t.Fatalf("%d parentCss wrappers, want %d", got, MaxParentCSS)
	}
}

func strPtr(s string) *string { return &s }
