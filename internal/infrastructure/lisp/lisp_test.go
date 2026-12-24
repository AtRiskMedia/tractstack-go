package lisp

import (
	"reflect"
	"testing"
)

type home string

func (h home) GetHomeSlug() string { return string(h) }

func TestLexer(t *testing.T) {
	for _, c := range []struct {
		in   string
		want []Token
	}{
		{"", []Token{}},
		{"goto", []Token{"goto"}},
		{"(goto home)", []Token{[]Token{"goto", "home"}}},
		{"(goto (storyFragment about))", []Token{[]Token{"goto", []Token{"storyFragment", "about"}}}},
		{"(goto\t(storyFragmentPane about\npane1))", []Token{[]Token{"goto", []Token{"storyFragmentPane", "about", "pane1"}}}},
		{`(goto (url "https://example.com/a"))`, []Token{[]Token{"goto", []Token{"url", []Token{"https://example.com/a"}}}}},
		{"(goto (bunny video 30))", []Token{[]Token{"goto", []Token{"bunny", "video", "30"}}}},
		{"(x 1.5)", []Token{[]Token{"x", "1.5"}}},
		{"(goto home", []Token{[]Token{"goto", "home"}}},
	} {
		got, rest, err := Lexer(c.in, false)
		if err != nil || rest != "" || !reflect.DeepEqual(got, c.want) {
			t.Errorf("Lexer(%q) = %#v, %q, %v; want %#v", c.in, got, rest, err, c.want)
		}
	}
}

func TestPreParseAction(t *testing.T) {
	for _, c := range []struct {
		name, in, slug string
		isContext      bool
		want           string
	}{
		{"home", "(goto (home))", "", false, "/"},
		{"a page", "(goto (storyFragment about))", "", false, "/about"},
		{"the home page by its slug", "(goto (storyFragment hello))", "", false, "/"},
		{"a page with no slug", "(goto (storyFragment))", "", false, "/"},
		{"a pane of a page", "(goto (storyFragmentPane about pane1))", "", false, "/about#pane1"},
		{"a pane of the home page", "(goto (storyFragmentPane hello pane1))", "", false, "/#pane1"},
		{"a pane with no pane id", "(goto (storyFragmentPane about))", "", false, ""},
		{"a context pane", "(goto (context intro))", "", false, "/context/intro"},
		{"context with no slug", "(goto (context))", "", false, "/context"},
		{"concierge", "(goto (concierge profile))", "", false, "/concierge/profile"},
		{"storykeep dashboard", "(goto (storykeep dashboard))", "", false, "/storykeep"},
		{"storykeep login", "(goto (storykeep login))", "", false, "/storykeep/login?force=true"},
		{"storykeep edit of a page", "(goto (storykeep))", "about", false, "/about/edit"},
		{"storykeep edit of a context pane", "(goto (storykeep))", "intro", true, "/context/intro/edit"},
		{"sandbox claim", "(goto (sandbox claim))", "", false, "/sandbox/claim"},
		{"a url, unquoted", "(goto (url https://example.com/a))", "", false, "https://example.com/a"},
		{"a url, quoted", `(goto (url "https://example.com/a"))`, "", false, "https://example.com/a"},
		{"a url with a space, quoted", `(goto (url "https://example.com/a b"))`, "", false, "https://example.com/a b"},
		{"a video at a time", "(goto (bunny video 30))", "", false, "/video?t=30s"},
		{"a video with no time", "(goto (bunny video))", "", false, ""},
		{"a page whose slug is all digits", "(goto (storyFragment 2024))", "", false, "/2024"},
		{"a page whose slug has a leading zero", "(goto (storyFragment 007))", "", false, "/007"},
		{"flat form", "(goto storyFragment about)", "", false, "/about"},
		{"declare is no link", "(goto (declare tea BELIEVES_YES))", "", false, ""},
		{"not a goto", "(declare tea BELIEVES_YES)", "", false, ""},
		{"unknown target", "(goto (nowhere x))", "", false, ""},
		{"empty", "", "", false, ""},
	} {
		tokens, _, err := Lexer(c.in, false)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if got := PreParseAction(tokens, c.slug, c.isContext, home("hello")); got != c.want {
			t.Errorf("%s: %q = %q, want %q", c.name, c.in, got, c.want)
		}
	}
	tokens, _, _ := Lexer("(goto (storyFragment about))", false)
	if got := PreParseAction(tokens, "", false, nil); got != "/about" {
		t.Errorf("no brand config: %q, want /about", got)
	}
}

func TestParse(t *testing.T) {
	invalid := &ParsedAction{RenderAs: "button"}
	clicked := func(lisp string) map[string]string {
		return map[string]string{"beliefId": "pane1", "beliefType": "Pane", "beliefValue": "CLICKED", "beliefObject": lisp}
	}
	for _, c := range []struct {
		name, in string
		want     *ParsedAction
	}{
		{"empty", "", invalid},
		{"only brackets", "()", invalid},
		{"unknown command", "(dance now)", invalid},
		{"goto a page", "(goto (storyFragment about))", &ParsedAction{IsValid: true, RenderAs: "a", Href: "/about", HxVals: clicked("(goto (storyFragment about))")}},
		{"goto the home page by slug", "(goto (storyFragment hello))", &ParsedAction{IsValid: true, RenderAs: "a", Href: "/", HxVals: clicked("(goto (storyFragment hello))")}},
		{"goto home", "(goto (home))", &ParsedAction{IsValid: true, RenderAs: "a", Href: "/", HxVals: clicked("(goto (home))")}},
		{"goto a pane", "(goto (storyFragmentPane about p2))", &ParsedAction{IsValid: true, RenderAs: "a", Href: "/about#p2", HxVals: clicked("(goto (storyFragmentPane about p2))")}},
		{"goto a pane of the home page", "(goto (storyFragmentPane hello p2))", &ParsedAction{IsValid: true, RenderAs: "a", Href: "/#p2", HxVals: clicked("(goto (storyFragmentPane hello p2))")}},
		{"goto a pane with no pane id", "(goto (storyFragmentPane about))", &ParsedAction{IsValid: true, RenderAs: "a", Href: "#", HxVals: clicked("(goto (storyFragmentPane about))")}},
		{"goto a context pane", "(goto (context intro))", &ParsedAction{IsValid: true, RenderAs: "a", Href: "/context/intro", HxVals: clicked("(goto (context intro))")}},
		{"goto a quoted url", `(goto (url "https://example.com/a b"))`, &ParsedAction{IsValid: true, RenderAs: "a", Href: "https://example.com/a b", HxVals: clicked(`(goto (url "https://example.com/a b"))`)}},
		{"goto with no target", "(goto)", &ParsedAction{IsValid: true, RenderAs: "a", Href: "#", HxVals: clicked("(goto)")}},
		{"goto an unknown target", "(goto (nowhere x))", &ParsedAction{IsValid: true, RenderAs: "a", Href: "#", HxVals: clicked("(goto (nowhere x))")}},
		{"declare", "(declare tea BELIEVES_YES)", &ParsedAction{IsValid: true, RenderAs: "button", HxVals: map[string]string{"beliefId": "tea", "beliefType": "Belief", "beliefValue": "BELIEVES_YES", "paneId": "pane1"}}},
		{"declare with no value", "(declare tea)", invalid},
		{"identifyAs", "(identifyAs role guest)", &ParsedAction{IsValid: true, RenderAs: "button", HxVals: map[string]string{"beliefId": "role", "beliefType": "Belief", "beliefVerb": "IDENTIFY_AS", "beliefObject": "guest", "paneId": "pane1"}}},
		{"identifyAs a quoted value", `(identifyAs role "a guest")`, &ParsedAction{IsValid: true, RenderAs: "button", HxVals: map[string]string{"beliefId": "role", "beliefType": "Belief", "beliefVerb": "IDENTIFY_AS", "beliefObject": "a guest", "paneId": "pane1"}}},
		{"modal code hook", "(modal codehook cal)", &ParsedAction{IsValid: true, RenderAs: "button", IsClientSideEvent: true, ClientSideEventName: "open-modal", ClientSidePayload: map[string]string{"hookId": "cal"}}},
		{"modal url", "(modal url /context/intro)", &ParsedAction{IsValid: true, RenderAs: "button", IsClientSideEvent: true, ClientSideEventName: "open-modal", ClientSidePayload: map[string]string{"url": "/context/intro"}}},
		{"modal of an unknown kind", "(modal picture x)", invalid},
		{"modal with no target", "(modal codehook)", invalid},
		{"bunnyMoment", "(bunnyMoment (252933/3ed9 30))", &ParsedAction{IsValid: true, RenderAs: "button", IsClientSideEvent: true, ClientSideEventName: "update-video", ClientSidePayload: map[string]string{"videoId": "252933/3ed9", "time": "30"}}},
		{"bunnyMoment with one value", "(bunnyMoment (252933/3ed9))", invalid},
		{"bunnyMoment with no brackets", "bunnyMoment 1 2", invalid},
	} {
		if got := Parse(c.in, "pane1", "hello"); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: Parse(%q) = %+v, want %+v", c.name, c.in, got, c.want)
		}
	}
}
