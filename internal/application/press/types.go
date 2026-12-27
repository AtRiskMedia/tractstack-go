// Package press makes a first draft of a site from what its author has already published:
// it reads the source, works out who they are, plans the pages, and has every section
// drafted. Each step is kept, so nothing paid for is asked twice.
package press

import (
	"encoding/json"

	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/sitereader"
)

// Source is what a first draft is made from.
type Source struct {
	// Kind is website, youtube, words, answers or suitcase.
	Kind    string `json:"kind"`
	Address string `json:"address,omitempty"`
	// Words is a text the author pasted.
	Words string `json:"words,omitempty"`
	// Answers are to: what you do and for whom; what a visitor should do; what people
	// should know about you.
	Answers []string `json:"answers,omitempty"`
	// Videos are addresses of videos given with the answers.
	Videos []string `json:"videos,omitempty"`
	// Type is the kind of site the author asked for; empty lets the material say.
	Type string `json:"type,omitempty"`
}

// Fact is something the source says. Quote is its own words, From the page they are
// on, or "author" for a line the author typed about a kind of visitor.
type Fact struct {
	ID    string `json:"id"`
	Fact  string `json:"fact"`
	Quote string `json:"quote"`
	When  string `json:"when"`
	Kind  string `json:"kind"`
	From  string `json:"from"`
}

// Link is a label and where it leads.
type Link struct {
	Label string `json:"label"`
	Href  string `json:"href"`
}

// Picture is what the model saw in a picture.
type Picture struct {
	ID         string `json:"id"`
	Shows      string `json:"shows"`
	Large      bool   `json:"large"`
	EvidenceOf string `json:"evidenceOf"`
}

// Study is who the source says these people are.
type Study struct {
	Name     string `json:"name"`
	Language string `json:"language"`
	Type     string `json:"type"`
	WhyType  string `json:"whyType"`
	OneLine  string `json:"oneLine"`
	Visitors []struct {
		Who   string `json:"who"`
		Wants string `json:"wants"`
	} `json:"visitors"`
	Tension string `json:"tension"`
	Voice   struct {
		Sounds string   `json:"sounds"`
		Keep   []string `json:"keep"`
		Avoid  []string `json:"avoid"`
	} `json:"voice"`
	Facts        []Fact    `json:"facts"`
	Destinations []Link    `json:"destinations"`
	Pictures     []Picture `json:"pictures"`
	Look         struct {
		Present string `json:"present"`
		Keep    string `json:"keep"`
	} `json:"look"`
	Gaps []string `json:"gaps"`
}

// Visitor is a path that is in the content already: what it answers, for whom, and the
// words it was found in.
type Visitor struct {
	Key  string `json:"key"`
	Name string `json:"name"`
	// Came is why they came, as they would tell a friend.
	Came string `json:"came,omitempty"`
	// What says what of the content the path is made of. Found is that content, word for
	// word, and Items the titles of services, events or questions that belong to it.
	What  string   `json:"what,omitempty"`
	Found []Said   `json:"found,omitempty"`
	Items []string `json:"items,omitempty"`
	// Needs are how drafts made before 2.20.0 kept what was found.
	Needs []Need `json:"needs,omitempty"`
	// Action is what they do next, and Href where.
	Action string `json:"action,omitempty"`
	Href   string `json:"href,omitempty"`
	// By is always loop now. A path is found, never made up.
	By string `json:"by"`
}

// Need is a question a visitor comes with, and what the source says to it.
type Need struct {
	Need string `json:"need"`
	// Found is the source's own words, each from the page at From.
	Found []Said `json:"found"`
	// Items are titles from the lists, when things or people are the answer.
	Items []string `json:"items"`
}

// Said is a passage of the source.
type Said struct {
	Words string `json:"words"`
	From  string `json:"from"`
}

// Palette is the look's colours, as hex.
type Palette struct {
	Ink    string `json:"ink"`
	Paper  string `json:"paper"`
	Accent string `json:"accent"`
	Second string `json:"second"`
	Quiet  string `json:"quiet"`
}

// Look ties the panes together. Fonts is the id of a pair in the core set, empty on
// a site that keeps its own.
type Look struct {
	Idea    string   `json:"idea"`
	Palette Palette  `json:"palette"`
	Bands   []string `json:"bands"`
	Fonts   string   `json:"fonts"`
	Rules   []string `json:"rules"`
}

// Pane is one section as it is planned.
type Pane struct {
	ID          string   `json:"id"`
	Kind        string   `json:"kind"`
	Question    string   `json:"question"`
	Job         string   `json:"job"`
	Heading     string   `json:"heading"`
	Points      []string `json:"points"`
	VisibleText []string `json:"visibleText"`
	Facts       []string `json:"facts"`
	Pictures    []string `json:"pictures"`
	Actions     []Link   `json:"actions"`
	Layout      string   `json:"layout"`
	Background  string   `json:"background"`
	VideoID     string   `json:"videoId"`
	// Block is how a pane of a list is shown. Its kind is people, news, events or questions.
	Block *ListPane `json:"block,omitempty"`
}

// ListPane is a list shown by one of the site's own blocks.
type ListPane struct {
	Layout string `json:"layout"`
	Band   string `json:"band"`
	Limit  int    `json:"limit"`
	// Only names the items shown, by their titles in the plan and by their keys once it is
	// put right. Empty shows them all.
	Only []string `json:"only"`
}

// Page is one page as it is planned.
type Page struct {
	Slug string `json:"slug"`
	// Title is written before the sections, which are drafted while the rest is written: a
	// model is sent a schema's names sorted, and "name" comes before "panes".
	Title       string `json:"name"`
	Description string `json:"description"`
	Panes       []Pane `json:"panes"`
	// Facts are what the page's own source says beyond the study.
	Facts []Fact `json:"facts,omitempty"`
}

// Plan is the whole site as it is planned.
type Plan struct {
	// About is what the site says of itself where no page does: under its name, in search
	// results and in shared links.
	About      SiteWords `json:"about"`
	Look       Look      `json:"look"`
	Menu       []Link    `json:"menu"`
	FooterLine string    `json:"footerLine"`
	Pages      []Page    `json:"pages"`
}

// SiteWords are a site's slogan and its description.
type SiteWords struct {
	Slogan      string `json:"slogan"`
	Description string `json:"description"`
}

// Path is one answer to the question, and the section held for whoever gives it.
type Path struct {
	Visitor string `json:"visitor"`
	Answer  string `json:"answer"`
	Pane    Pane   `json:"pane"`
}

// Paths is the question a page asks its visitors.
type Paths struct {
	Question string `json:"question"`
	Paths    []Path `json:"paths"`
}

// readResult is what the read step keeps.
type readResult struct {
	Site   *sitereader.Site   `json:"site"`
	Videos []sitereader.Video `json:"videos,omitempty"`
	// Pictures are those that were copied, with the size they have at their address.
	Pictures []StoredPicture `json:"pictures"`
}

// StoredPicture is a picture copied into the build's folder.
type StoredPicture struct {
	ID     string `json:"id"`
	Width  int    `json:"width"`
	Height int    `json:"height"`
	Alt    string `json:"alt"`
	Near   string `json:"near"`
	From   string `json:"from"`
	Page   string `json:"page,omitempty"`
}

// Brief is what a section is drafted from. It stays with the pane when it is saved,
// so the section can be changed later by the same rules.
type Brief struct {
	// Key changes when anything in the brief does.
	Key      string   `json:"key"`
	Topic    string   `json:"topic"`
	Notes    string   `json:"notes"`
	Facts    []string `json:"facts"`
	Pictures []string `json:"pictures"`
}

// replyResult is the model's draft of a section.
type replyResult struct {
	Reply  string `json:"reply"`
	Vendor string `json:"vendor"`
	Model  string `json:"model"`
}

// Made is a section made into a pane by the browser.
type Made struct {
	// Brief is the key of the brief it was made from.
	Brief string `json:"brief"`
	// Kind is creative, standard or block.
	Kind string `json:"kind"`
	// Pane is the suitcase's own shape for a pane's content.
	Pane   json.RawMessage `json:"pane"`
	Made   json.RawMessage `json:"made,omitempty"`
	Notes  []string        `json:"notes,omitempty"`
	Edited bool            `json:"edited"`
}

// Card is what the author changed on "Here's who we think you are". A nil part was
// left as it was.
type Card struct {
	Name     *string `json:"name,omitempty"`
	OneLine  *string `json:"oneLine,omitempty"`
	Language *string `json:"language,omitempty"`
}
