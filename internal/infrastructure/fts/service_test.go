package fts

import (
	"strings"
	"testing"
)

func TestSearchText(t *testing.T) {
	long := strings.Repeat("ab", 26)
	for input, want := range map[string]string{
		"": "",
		"# The **Opening** Hours\n\n- we're _open_ 24/7 in 2026":               "opening hours open",
		"visitor's e-mail, don't; O’Brien":                                     "visitor mail don brien",
		"café naïve москва 東京タワー":                                              "café naïve москва 東京タワー",
		"résumé हिन्दी":                                                      "résumé हिन्दी",
		"mp3 covid-19 aaa " + long:                                             "mp3 covid",
		"`youtube(abc|Secret)` shown":                                          "shown",
		"see https://example.com/path now <strong class=\"big\">bold</strong>": "see now bold",
		"[the manual](/company)[booking](/calendar)":                           "manual booking",
		"![alt text](/photo) and ![](/media/picture)":                          "",
		"to the and 24": "",
	} {
		if got := SearchText(input); got != want {
			t.Errorf("SearchText(%q) = %q, want %q", input, got, want)
		}
	}
	if fifty := strings.Repeat("дж", 25); SearchText(fifty) != fifty {
		t.Error("a word of 50 letters is left out")
	}
}

func TestBuildMatchQuery(t *testing.T) {
	for input, want := range map[string]string{
		"":               "",
		"   ":            "",
		`"(`:             "",
		"C++":            "",
		"we've":          "",
		"24/7":           "",
		"a\x00b":         "",
		"hello":          `"hello"*`,
		"Hello, wor":     `"hello" "wor"*`,
		"welcome to the": `"welcome"`,
		"welcome th":     `"welcome"`,
		"how to book":    `"book"*`,
		"2026 guide":     `"guide"*`,
		"covid 19":       `"covid"`,
		"don't":          `"don"`,
		"visitor’s":      `"visitor"`,
		"e-mail":         `"mail"*`,
		"foo:bar":        `"foo" "bar"*`,
		"NEAR(abc def)":  `"near" "abc" "def"*`,
		"the":            `"the"*`,
		"to the":         `"the"*`,
		"CAFÉ":           `"café"*`,
		"résumé":       "\"résumé\"*",
	} {
		if got := BuildMatchQuery(input); got != want {
			t.Errorf("BuildMatchQuery(%q) = %s, want %s", input, got, want)
		}
	}
	if sixty := strings.Repeat("é", 60); LimitQuery(sixty) != sixty {
		t.Error("the limit counts bytes, not characters")
	}
	if got := BuildMatchQuery(strings.Repeat("word ", 19) + "abcdefgh"); !strings.HasSuffix(got, ` "abcde"*`) {
		t.Errorf("the cut is not at 100 characters: %s", got)
	}
}

func TestPaneText(t *testing.T) {
	if got := PaneText(map[string]any{"nodes": []any{}}, "body"); got != "body" {
		t.Errorf("markdown pane = %q", got)
	}
	element := func(tag, text string) any {
		return map[string]any{"tag": tag, "children": []any{map[string]any{"tag": "text", "text": text}}}
	}
	creative := map[string]any{"htmlAst": map[string]any{"tree": []any{
		element("style", ".hidden{}"), element("script", "track()"),
		map[string]any{"tag": "div", "children": []any{element("a", "Book"), element("a", "Learn")}},
	}}}
	if got := strings.Join(strings.Fields(PaneText(creative, "")), " "); got != "Book Learn" {
		t.Errorf("creative pane = %q", got)
	}
}

func TestResourceBodyText(t *testing.T) {
	for _, tc := range []struct {
		body any
		want string
	}{
		{"one", "one"},
		{[]any{"one", 2.0, "two"}, "one two"},
		{nil, ""},
		{5.0, ""},
	} {
		if got := ResourceBodyText(map[string]any{"body": tc.body}); got != tc.want {
			t.Errorf("ResourceBodyText(%v) = %q, want %q", tc.body, got, tc.want)
		}
	}
}
