package markdown

import (
	"strings"
	"testing"
)

// Words that are apart on the page stay apart in the markdown, which search reads.
func TestConvertedWordsStayApart(t *testing.T) {
	node := func(id, parent, tag, text string) any {
		return map[string]any{"id": id, "parentId": parent, "tagName": tag, "copy": text, "nodeType": "TagElement"}
	}
	for name, tc := range map[string]struct {
		nodes []any
		want  string
	}{
		"a link in a list item": {
			[]any{node("ul", "m", "ul", ""), node("li", "ul", "li", ""), node("t", "li", "text", "Read our "), node("a", "li", "a", ""), node("at", "a", "text", "pricing guide"), node("u", "li", "text", " today")},
			"- Read our pricing guide today",
		},
		"a numbered item": {
			[]any{node("ol", "m", "ol", ""), node("li", "ol", "li", ""), node("t", "li", "text", " Call "), node("a", "li", "a", ""), node("at", "a", "text", "us")},
			"1. Call us",
		},
		"a link next to a button": {
			[]any{node("p", "m", "p", ""), node("a", "p", "a", ""), node("at", "a", "text", "Book"), node("b", "p", "button", ""), node("bt", "b", "text", "Learn"), node("t", "p", "text", "more")},
			"Book Learn more",
		},
		"h5 and h6 above a paragraph": {
			[]any{node("h5", "m", "h5", ""), node("t5", "h5", "text", "Opening"), node("h6", "m", "h6", ""), node("t6", "h6", "text", "Hours"), node("p", "m", "p", ""), node("t", "p", "text", "Monday")},
			"##### Opening ###### Hours Monday",
		},
	} {
		got, err := NewConverter().ConvertNodesToMarkdown(append([]any{map[string]any{"id": "m", "nodeType": "Markdown"}}, tc.nodes...))
		if err != nil {
			t.Fatal(err)
		}
		if joined := strings.Join(strings.Fields(got), " "); joined != tc.want {
			t.Errorf("%s: %q, want %q", name, joined, tc.want)
		}
	}
}

// A pane's markdown holds each of its blocks and grid columns once.
func TestPaneMarkdown(t *testing.T) {
	node := func(id, parent, nodeType, tag, text string) any {
		return map[string]any{"id": id, "parentId": parent, "nodeType": nodeType, "tagName": tag, "copy": text}
	}
	options := map[string]any{"nodes": []any{
		node("m", "pane", "Markdown", "", ""), node("p1", "m", "TagElement", "p", ""), node("t1", "p1", "TagElement", "text", "Block"),
		node("g", "pane", "GridLayoutNode", "", ""),
		node("c1", "g", "Markdown", "", ""), node("p2", "c1", "TagElement", "p", ""), node("t2", "p2", "TagElement", "text", "Left"),
		node("c2", "g", "Markdown", "", ""), node("p3", "c2", "TagElement", "p", ""), node("t3", "p3", "TagElement", "text", "Right"),
	}}
	for name, tc := range map[string]struct {
		options map[string]any
		want    string
	}{
		"blocks and columns": {options, "Block\n\nLeft\n\nRight"},
		"no nodes":           {map[string]any{"nodes": []any{}}, ""},
		"no options":         {nil, ""},
	} {
		if got, err := NewConverter().PaneMarkdown("pane", tc.options); err != nil || got != tc.want {
			t.Errorf("%s: %q, %v, want %q", name, got, err, tc.want)
		}
	}
}
