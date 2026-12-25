package templates

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/AtRiskMedia/tractstack-go/internal/domain/entities/rendering"
	"golang.org/x/net/html"
)

// The digest of pane_contract.json. astro-tractstack holds the same line in
// tests/paneContract.test.ts, beside its copy of the file. Change the file in
// both repos, then this line in both.
const paneContractDigest = "0cc84db1b05fb3c3cca8124d255629b5e6f5dc609d4883300ce8dca77dd0b7bb"

func TestPaneContractDigest(t *testing.T) {
	sum := sha256.Sum256(paneContractJSON)
	if got := hex.EncodeToString(sum[:]); got != paneContractDigest {
		t.Fatalf("pane_contract.json has changed: its digest is %s.\nCopy the file to astro-tractstack/templates/src/constants/paneContract.json and set this digest in both repos' tests.", got)
	}
}

// served puts one element to the live policy and returns it as it comes out.
func served(tag string, attrs map[string]string) string {
	renderer := &HastRenderer{}
	node := rendering.HTMLASTNode{Tag: tag, Attrs: attrs}
	if !isVoidTag(tag) {
		node.Children = []rendering.HTMLASTNode{astText("x")}
	}
	return renderer.policy().Sanitize(renderer.renderBody([]rendering.HTMLASTNode{node}))
}

// A value each stored attribute is served with.
var contractValues = map[string]string{
	"class": "a", "style": "color: red", "src": "/a.png", "srcset": "/a.png 2x", "alt": "A picture",
	"href": "/about", "target": "_blank", "role": "note", "data-callback": "(goto (home))",
	"data-external": "true", "data-bunny-payload": "{}", "type": "a", "value": "3",
	"viewBox": "0 0 24 24", "xmlns": "http://www.w3.org/2000/svg", "preserveAspectRatio": "none",
	"d": "M0 0h24", "fill": "none",
}

// The element each stored attribute is served on. An attribute not named here
// is served on any element.
var contractHomes = map[string]string{"src": "img", "srcset": "img", "alt": "img", "href": "a"}

func hasAttr(out, name string) bool {
	return strings.Contains(out, " "+strings.ToLower(name)+`="`)
}

// The file and the policy agree, both ways: everything the file lists is
// served, and what it leaves out is not.
func TestPaneContractMatchesPolicy(t *testing.T) {
	c := creative

	for _, tag := range c.EditableTags {
		if out := served(tag, nil); !strings.HasPrefix(out, "<"+tag+">") {
			t.Errorf("editable tag %s is not served: %s", tag, out)
		}
	}
	// A wrapper is renamed in the browser because the policy does not serve it.
	for _, tag := range c.WrapperTags {
		if out := served(tag, map[string]string{"class": "a"}); out != "x" {
			t.Errorf("wrapper tag %s is served, so it need not be renamed: %s", tag, out)
		}
	}
	for _, tag := range c.HandleTags {
		attrs := map[string]string{"class": "a"}
		if out := served(tag, attrs); !strings.HasPrefix(out, "<"+tag+" ") {
			t.Errorf("handle tag %s is not served: %s", tag, out)
		}
	}
	for _, tag := range c.VoidTags {
		if out := served(tag, map[string]string{"class": "a"}); strings.Contains(out, "</"+tag+">") {
			t.Errorf("void tag %s is written with a closing tag: %s", tag, out)
		}
	}

	for _, name := range c.StoredAttributes {
		value, ok := contractValues[name]
		if !ok {
			t.Fatalf("no test value for stored attribute %s", name)
		}
		tag := contractHomes[name]
		if tag == "" {
			tag = "div"
		}
		if out := served(tag, map[string]string{name: value}); !hasAttr(out, name) {
			t.Errorf("stored attribute %s is not served on %s: %s", name, tag, out)
		}
	}
	for tag, names := range c.StoredAttributesByTag {
		for _, name := range names {
			if out := served(tag, map[string]string{name: contractValues[name]}); !hasAttr(out, name) {
				t.Errorf("stored attribute %s is not served on %s: %s", name, tag, out)
			}
		}
	}
	// What the per-tag list names is served nowhere else, and what was stored
	// before 2.17.0 and is in neither list is served nowhere.
	for _, tag := range []string{"div", "a", "button", "p", "img"} {
		for _, name := range []string{"type", "value", "placeholder"} {
			if out := served(tag, map[string]string{"class": "a", name: "3"}); hasAttr(out, name) {
				t.Errorf("%s is served on %s and is not in the contract: %s", name, tag, out)
			}
		}
	}
	if out := served("li", map[string]string{"placeholder": "3"}); hasAttr(out, "placeholder") {
		t.Errorf("placeholder is served on li: %s", out)
	}

	for _, tag := range c.IconTags {
		for _, name := range c.IconAttributes {
			if out := served(tag, map[string]string{name: contractValues[name]}); !hasAttr(out, name) {
				t.Errorf("icon attribute %s is not served on %s: %s", name, tag, out)
			}
		}
		for _, name := range []string{"stroke", "stroke-width", "width", "height", "points", "cx"} {
			if out := served(tag, map[string]string{"class": "a", name: "1"}); hasAttr(out, name) {
				t.Errorf("icon attribute %s is served on %s and is not in the contract: %s", name, tag, out)
			}
		}
	}
	for _, name := range c.IconAttributes {
		if name == "fill" || name == "xmlns" {
			continue
		}
		if out := served("div", map[string]string{"class": "a", name: contractValues[name]}); hasAttr(out, name) {
			t.Errorf("icon attribute %s is served outside an icon: %s", name, out)
		}
	}
	for _, tag := range []string{"circle", "rect", "line", "polyline", "polygon", "g", "use", "defs"} {
		if out := served(tag, map[string]string{"class": "a"}); strings.Contains(out, "<"+tag) {
			t.Errorf("icon shape %s is served and is not in the contract: %s", tag, out)
		}
	}

	for _, name := range c.AriaAttributes {
		if out := served("div", map[string]string{name: "true"}); !hasAttr(out, name) {
			t.Errorf("%s is not served: %s", name, out)
		}
	}
	for _, name := range []string{"aria-foo", "aria-labeledby", "aria"} {
		if out := served("div", map[string]string{"class": "a", name: "true"}); hasAttr(out, name) {
			t.Errorf("%s is served and is not in the contract: %s", name, out)
		}
	}

	// An editor-only attribute is served to the editor and never to a visitor.
	editor := &HastRenderer{ctx: &rendering.RenderContext{IsEditorPreview: true}}
	for _, name := range c.EditorAttributes {
		if out := served("div", map[string]string{"class": "a", name: "1"}); hasAttr(out, name) {
			t.Errorf("editor attribute %s is served to visitors: %s", name, out)
		}
		node := []rendering.HTMLASTNode{astEl("div", map[string]string{name: "1"}, astText("x"))}
		if out := editor.policy().Sanitize(editor.renderBody(node)); !hasAttr(out, name) {
			t.Errorf("editor attribute %s does not reach the editor: %s", name, out)
		}
	}

	addresses := map[string]string{"http": "http://example.com/a", "https": "https://example.com/a", "mailto": "mailto:a@example.com", "tel": "tel:+14165550100"}
	for _, scheme := range c.LinkSchemes {
		address, ok := addresses[scheme]
		if !ok {
			t.Fatalf("no test address for scheme %s", scheme)
		}
		if out := served("a", map[string]string{"href": address}); !strings.Contains(out, `href="`+address+`"`) {
			t.Errorf("a %s address is not served: %s", scheme, out)
		}
	}
	for _, address := range []string{"javascript:alert(1)", "sms:+14165550100", "ftp://example.com/a", "data:text/html,x", "vbscript:x", "file:///etc/passwd"} {
		if out := served("a", map[string]string{"class": "a", "href": address}); hasAttr(out, "href") {
			t.Errorf("%s is served and its scheme is not in the contract: %s", address, out)
		}
	}
	// The policy takes no address with a space in it; the browser takes the
	// spaces out of a phone number when HTML enters a pane.
	if out := served("a", map[string]string{"class": "a", "href": "tel:+1 (416) 555-0100"}); hasAttr(out, "href") {
		t.Errorf("a phone number with spaces is served; the browser's repair is no longer needed: %s", out)
	}
}

func servedJSON(t *testing.T, tree []rendering.HTMLASTNode) string {
	t.Helper()
	raw, err := json.Marshal(ServedTree(tree))
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func TestServedTree(t *testing.T) {
	text := astText
	withID := func(node rendering.HTMLASTNode, id string) rendering.HTMLASTNode {
		node.ID = id
		return node
	}
	cases := []struct {
		name string
		in   []rendering.HTMLASTNode
		want string
	}{
		{"what is served is kept as it is",
			[]rendering.HTMLASTNode{astEl("section", map[string]string{"class": "a", "style": "color: red"},
				withID(astEl("h2", map[string]string{"class": "b"}, withID(text("T"), "t1")), "h1"),
				astEl("svg", map[string]string{"viewBox": "0 0 24 24", "fill": "none", "class": "c"}, astEl("path", map[string]string{"d": "M0 0"})))},
			`[{"tag":"section","attrs":{"class":"a","style":"color: red"},"children":[{"tag":"h2","attrs":{"class":"b"},"children":[{"tag":"text","text":"T","id":"t1"}],"id":"h1"},{"tag":"svg","attrs":{"class":"c","fill":"none","viewBox":"0 0 24 24"},"children":[{"tag":"path","attrs":{"d":"M0 0"}}]}]}]`},
		{"two images: the one whose address is not served loses the address, not its place",
			[]rendering.HTMLASTNode{astEl("div", nil,
				withID(astEl("img", map[string]string{"src": "x:y", "alt": "Bad", "data-file-id": "f1"}), "i1"),
				withID(astEl("img", map[string]string{"src": "/a.png", "alt": "Good", "srcset": "/a.png 2x"}), "i2"))},
			`[{"tag":"div","children":[{"tag":"img","attrs":{"alt":"Bad","data-file-id":"f1"},"id":"i1"},{"tag":"img","attrs":{"alt":"Good","src":"/a.png","srcset":"/a.png 2x"},"id":"i2"}]}]`},
		{"a form goes and its words stay",
			[]rendering.HTMLASTNode{astEl("div", nil, astEl("form", map[string]string{"class": "f"},
				astEl("label", nil, text("Name")), astEl("input", map[string]string{"type": "text", "placeholder": "You"}),
				astEl("button", map[string]string{"type": "submit", "value": "x", "class": "btn"}, text("Send"))))},
			`[{"tag":"div","children":[{"tag":"text","text":"Name"},{"tag":"button","attrs":{"class":"btn"},"children":[{"tag":"text","text":"Send"}]}]}]`},
		{"what the policy drops with its content goes with its content",
			[]rendering.HTMLASTNode{astEl("div", nil, astEl("script", nil, text("alert(1)")), astEl("style", nil, text("p{}")),
				astEl("iframe", map[string]string{"src": "/x"}, text("frame")), astEl("p", nil, text("Kept")))},
			`[{"tag":"div","children":[{"tag":"p","children":[{"tag":"text","text":"Kept"}]}]}]`},
		{"a tag that is not a plain name is dropped whole",
			[]rendering.HTMLASTNode{astEl("p", nil, text("Before"), astEl("o:p", nil, text("word")), text("After"))},
			`[{"tag":"p","children":[{"tag":"text","text":"Before"},{"tag":"text","text":"After"}]}]`},
		{"a link is never removed, and an address that is not served becomes #",
			[]rendering.HTMLASTNode{astEl("div", nil,
				withID(astEl("a", nil, text("None")), "a1"),
				astEl("a", map[string]string{"href": "#"}, text("Unset")),
				astEl("a", map[string]string{"href": "#", "class": "k"}, text("Unset styled")),
				astEl("a", map[string]string{"href": "javascript:alert(1)", "class": "k"}, text("Bad")),
				astEl("a", map[string]string{"href": "tel:+14165550100"}, text("Call")),
				astEl("a", map[string]string{"href": "#", "data-callback": "(goto (home))", "data-external": "false"}, text("Action")))},
			`[{"tag":"div","children":[{"tag":"a","children":[{"tag":"text","text":"None"}],"id":"a1"},{"tag":"a","attrs":{"href":"#"},"children":[{"tag":"text","text":"Unset"}]},{"tag":"a","attrs":{"class":"k","href":"#"},"children":[{"tag":"text","text":"Unset styled"}]},{"tag":"a","attrs":{"class":"k","href":"#"},"children":[{"tag":"text","text":"Bad"}]},{"tag":"a","attrs":{"href":"tel:+14165550100"},"children":[{"tag":"text","text":"Call"}]},{"tag":"a","attrs":{"data-callback":"(goto (home))","data-external":"false","href":"#"},"children":[{"tag":"text","text":"Action"}]}]}]`},
		{"attributes that are not served go; an event handler never comes back",
			[]rendering.HTMLASTNode{astEl("div", map[string]string{"type": "a", "value": "b", "placeholder": "c", "aria-label": "L", "aria-foo": "x", "role": "note", "onclick": "x()", "hx-post": "/x"},
				astEl("button", map[string]string{"data-callback": "(goto (home))", "onclick": "x()", "type": "button"}, text("Go")),
				astEl("ol", map[string]string{"type": "a"}, astEl("li", map[string]string{"value": "3", "type": "i"}, text("x"))))},
			`[{"tag":"div","attrs":{"aria-label":"L","role":"note"},"children":[{"tag":"button","attrs":{"data-callback":"(goto (home))"},"children":[{"tag":"text","text":"Go"}]},{"tag":"ol","attrs":{"type":"a"},"children":[{"tag":"li","attrs":{"type":"i","value":"3"},"children":[{"tag":"text","text":"x"}]}]}]}]`},
		{"a wrapper tag that reached the tree goes, and what it holds stays",
			[]rendering.HTMLASTNode{astEl("header", map[string]string{"class": "h"}, astEl("nav", nil, astEl("p", nil, text("Menu"))))},
			`[{"tag":"p","children":[{"tag":"text","text":"Menu"}]}]`},
	}
	for _, c := range cases {
		if got := servedJSON(t, c.in); got != c.want {
			t.Errorf("%s:\n got %s\nwant %s", c.name, got, c.want)
		}
	}
}

// Serving the served tree gives the page that serving the tree gives, and
// serving it a second time changes nothing.
func TestServedTreeServesTheSamePage(t *testing.T) {
	trees := [][]rendering.HTMLASTNode{
		{astEl("section", map[string]string{"class": "a", "type": "x"},
			astEl("form", nil, astEl("label", nil, astText("Name")), astEl("textarea", nil, astText("a < b"))),
			astEl("span", nil, astEl("span", map[string]string{"class": "s"}, astText("in"))),
			astEl("a", map[string]string{"href": "https://example.com", "data-external": "true"}, astText("Out")),
			astEl("button", map[string]string{"data-callback": "(goto (home))"}, astText("Home")),
			astEl("img", map[string]string{"src": "/a.png", "srcset": "javascript:x 2x", "alt": "A"}),
			astEl("svg", map[string]string{"viewBox": "0 0 1 1", "stroke": "red"}, astEl("circle", map[string]string{"r": "1"}), astEl("path", map[string]string{"d": "M0 0"})),
			astEl("video", map[string]string{"src": "/v.mp4"}, astEl("source", map[string]string{"src": "/v.mp4"})),
		)},
	}
	renderer := &HastRenderer{}
	// renderNode writes attributes in no fixed order, so the page is compared
	// token by token with each tag's attributes sorted.
	page := func(tree []rendering.HTMLASTNode) string {
		var sb strings.Builder
		tokenizer := html.NewTokenizer(strings.NewReader(renderer.policy().Sanitize(renderer.renderBody(tree))))
		for tokenizer.Next() != html.ErrorToken {
			token := tokenizer.Token()
			sort.Slice(token.Attr, func(i, j int) bool { return token.Attr[i].Key < token.Attr[j].Key })
			sb.WriteString(token.String())
		}
		return sb.String()
	}
	// The one difference: a link whose address is not served. As stored before
	// 2.17.0 it came out as a link with no address; now its address is "#", and
	// it comes out as its words until the user sets it.
	unserved := []rendering.HTMLASTNode{astEl("p", nil, astEl("a", map[string]string{"href": "sms:1"}, astText("Text us")))}
	if got, want := page(unserved), `<p><a rel="nofollow">Text us</a></p>`; got != want {
		t.Errorf("got %s, want %s", got, want)
	}
	if got, want := page(ServedTree(unserved)), `<p>Text us</p>`; got != want {
		t.Errorf("got %s, want %s", got, want)
	}
	for _, tree := range trees {
		once := ServedTree(tree)
		if page(once) != page(tree) {
			t.Errorf("the served tree gives another page:\n got %s\nwant %s", page(once), page(tree))
		}
		if twice := ServedTree(once); !reflect.DeepEqual(once, twice) {
			t.Errorf("serving twice changed the tree:\n once %+v\ntwice %+v", once, twice)
		}
	}
}

// Every tag the editor's parser gives a standard pane is rendered: the pane
// renderer writes the element, with its text inside.
func TestStandardContractTagsAreRendered(t *testing.T) {
	standard, err := readStandardContract(paneContractJSON)
	if err != nil {
		t.Fatal(err)
	}
	if len(standard.Tags) != 12 {
		t.Fatalf("a standard pane is given twelve tags, the contract names %d", len(standard.Tags))
	}
	for _, tag := range standard.Tags {
		element := map[string]any{"id": "el", "nodeType": "TagElement", "tagName": tag, "parentId": "md"}
		switch tag {
		case "a":
			element["href"] = "/about"
		case "button":
			// A button with no action is written empty and disabled.
			element["buttonPayload"] = map[string]any{"callbackPayload": "(goto (home))"}
		}
		html, cuts := renderPane(t, markdown("md"), element, text("t", "el", "Words of "+tag))
		if len(cuts) != 0 {
			t.Errorf("<%s> was cut: %+v", tag, cuts)
		}
		if !strings.Contains(html, "<"+tag) || !strings.Contains(html, "Words of "+tag) {
			t.Errorf("<%s> is not rendered with its text: %s", tag, html)
		}
	}
	// A tag the contract does not name and the renderer does not know is not written.
	html, _ := renderPane(t, markdown("md"), map[string]any{"id": "el", "nodeType": "TagElement", "tagName": "script", "parentId": "md"}, text("t", "el", "x"))
	if strings.Contains(html, "<script") {
		t.Errorf("a script element was rendered: %s", html)
	}
}
