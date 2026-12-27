// Package sitereader reads what a person or an organisation has already published on a
// website, so that a first draft can be made from it. It reads plain HTML, politely and
// within limits, and gives text with a mark where each picture stands, the pictures, and
// the links. Everything it gives is a stranger's words: data, never an instruction.
package sitereader

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	escape "html"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	htmltomarkdown "github.com/JohannesKaufmann/html-to-markdown/v2"
	"github.com/PuerkitoBio/goquery"
	"github.com/temoto/robotstxt"
	"golang.org/x/net/html/charset"

	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/webfetch"
)

const (
	MaxPages    = 15
	MaxPictures = 60
	maxPageSize = 5 << 20
	maxText     = 24_000 // characters of one page
	totalTime   = 60 * time.Second
	maxWait     = 20 * time.Second
	minWords    = 40 // fewer in all is a site with nothing to read without JavaScript
	robotName   = "TractStack"
)

// Problem is why a site gave nothing, in a word the screens have a sentence for.
type Problem string

const (
	ProblemAddress     Problem = "address"     // not an address that can be read
	ProblemUnreachable Problem = "unreachable" // nothing answered
	ProblemRefused     Problem = "refused"     // the site does not let itself be read
	ProblemEmpty       Problem = "empty"       // nothing to read without JavaScript
)

// Error is a site that could not be read.
type Error struct {
	Problem Problem
	Err     error
}

func (e *Error) Error() string { return fmt.Sprintf("site not read (%s): %v", e.Problem, e.Err) }
func (e *Error) Unwrap() error { return e.Err }

// Picture is a picture a page shows.
type Picture struct {
	ID      string `json:"id"`
	Address string `json:"address"`
	// Small is the same picture at about the size of a card, when the page offers one.
	Small string `json:"small,omitempty"`
	// Wide is how wide the page says the one at Address is, when it says.
	Wide int    `json:"wide,omitempty"`
	Alt  string `json:"alt"`
	// Near is the heading it stands under.
	Near string `json:"near"`
	Page string `json:"page"`
}

// Page is one page read. Its text has ⟦p1⟧ where picture p1 stands, and ⟦a1⟧ after the
// words of a link to another page of the site: Site.Ways says which.
type Page struct {
	Address     string `json:"address"`
	Title       string `json:"title"`
	Description string `json:"description"`
	Text        string `json:"text"`
}

// Link is somewhere a page leads that is not another page of the site: a shop, a profile,
// an email address.
type Link struct {
	Label   string `json:"label"`
	Address string `json:"address"`
}

// Site is what was read.
type Site struct {
	Address  string    `json:"address"`
	Language string    `json:"language"`
	Pages    []Page    `json:"pages"`
	Pictures []Picture `json:"pictures"`
	Links    []Link    `json:"links"`
	// Ways are the site's own pages that its text links to, by mark.
	Ways map[string]string `json:"ways,omitempty"`
	// Fonts and Colours are those its own CSS names, commonest first.
	Fonts   []string `json:"fonts"`
	Colours []string `json:"colours"`
	// Logo is the id of the picture that looks to be the logo.
	Logo string `json:"logo"`
}

// Reader reads one site at a time.
type Reader struct {
	client *webfetch.Client
	// Progress, when set, is told each page's address as it is asked for.
	Progress func(address string)
	wait     time.Duration
}

// New makes a reader on a client that may read any public address.
func New(client *webfetch.Client) *Reader {
	client.AllowHTTP = true
	return &Reader{client: client, wait: 250 * time.Millisecond}
}

// NormaliseAddress turns what a person types ("example.com/") into an address, or "".
func NormaliseAddress(typed string) string {
	typed = strings.TrimSpace(typed)
	if typed == "" || strings.ContainsAny(typed, " \t\n<>\"") {
		return ""
	}
	if !strings.Contains(typed, "://") {
		typed = "https://" + typed
	}
	address, err := url.Parse(typed)
	if err != nil || address.User != nil || !strings.Contains(address.Hostname(), ".") || address.Scheme != "https" && address.Scheme != "http" {
		return ""
	}
	address.Fragment = ""
	return address.String()
}

func siteHost(address *url.URL) string {
	return strings.TrimPrefix(strings.ToLower(address.Hostname()), "www.")
}

// key is an address without what does not change the page.
func key(address *url.URL) string {
	return siteHost(address) + strings.TrimSuffix(address.EscapedPath(), "/")
}

// get asks for an address, once more after the wait a busy site names.
func (r *Reader) get(ctx context.Context, address string, limit int64) (*webfetch.Page, error) {
	page, err := r.client.Get(ctx, address, limit)
	var status *webfetch.StatusError
	if errors.As(err, &status) && (status.Status == http.StatusTooManyRequests || status.Status == http.StatusServiceUnavailable) {
		wait := 5 * time.Second
		if seconds, parseErr := strconv.Atoi(status.RetryAfter); parseErr == nil && seconds > 0 {
			wait = time.Duration(seconds) * time.Second
		}
		if wait > maxWait {
			return nil, err
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(wait):
		}
		return r.client.Get(ctx, address, limit)
	}
	return page, err
}

// Read reads the site at an address: the page itself, then the likeliest others.
func (r *Reader) Read(ctx context.Context, address string) (*Site, error) {
	ctx, cancel := context.WithTimeout(ctx, totalTime)
	defer cancel()
	start, err := url.Parse(NormaliseAddress(address))
	if err != nil || start.Host == "" {
		return nil, &Error{ProblemAddress, errors.New("not an address")}
	}
	r.tell(start.String())
	first, err := r.get(ctx, start.String(), maxPageSize)
	if err != nil && start.Scheme == "https" && !strings.Contains(address, "://") {
		// Typed without http or https, and https does not answer.
		plain := *start
		plain.Scheme = "http"
		if page, plainErr := r.get(ctx, plain.String(), maxPageSize); plainErr == nil {
			first, err = page, nil
		}
	}
	if err != nil {
		return nil, unread(err)
	}

	home := first.URL
	robots := r.robots(ctx, home)
	if !allowed(robots, home) {
		return nil, &Error{ProblemRefused, errors.New("robots.txt")}
	}
	site := &Site{Address: home.String()}
	collect := newCollector(site)
	found := collect.page(first)

	seen := map[string]bool{key(start): true, key(home): true}
	var queue []*url.URL
	for _, candidate := range append(r.sitemap(ctx, home, robots), found...) {
		if siteHost(candidate) == siteHost(home) && !seen[key(candidate)] && worthReading(candidate) && !translated(home, candidate) && allowed(robots, candidate) {
			seen[key(candidate)] = true
			queue = append(queue, candidate)
		}
	}
	// What the site's own menu leads to comes before what is only in its text or sitemap.
	place := func(address *url.URL) int {
		if collect.menu[key(address)] && !idle.MatchString(address.EscapedPath()) {
			return rank(address) - 30
		}
		return rank(address)
	}
	slices.SortStableFunc(queue, func(a, b *url.URL) int { return place(a) - place(b) })
	for len(queue) > 0 && len(site.Pages) < MaxPages && ctx.Err() == nil {
		some := queue[:min(len(queue), together, MaxPages-len(site.Pages))]
		queue = queue[len(some):]
		select {
		case <-ctx.Done():
		case <-time.After(r.wait):
		}
		addresses := make([]string, len(some))
		for i, next := range some {
			addresses[i] = next.String()
		}
		for i, page := range r.several(ctx, addresses) {
			// One page that fails costs only itself.
			if page == nil || siteHost(page.URL) != siteHost(home) {
				continue
			}
			// An address that leads to one already read is that page again.
			if final := key(page.URL); final == key(some[i]) || !seen[final] {
				seen[final] = true
				collect.page(page)
			}
		}
	}
	collect.finish()

	words := 0
	for _, page := range site.Pages {
		words += len(strings.Fields(page.Text))
	}
	if words < minWords {
		return nil, &Error{ProblemEmpty, fmt.Errorf("%d words", words)}
	}
	return site, nil
}

// together is how many pages are asked for at a time, as a browser does.
const together = 4

// several gets a few pages at once, in the order they are asked for. One that could not be
// had is nil.
func (r *Reader) several(ctx context.Context, addresses []string) []*webfetch.Page {
	pages := make([]*webfetch.Page, len(addresses))
	var all sync.WaitGroup
	for i, address := range addresses {
		r.tell(address)
		all.Go(func() {
			if page, err := r.get(ctx, address, maxPageSize); err == nil {
				pages[i] = page
			}
		})
	}
	all.Wait()
	return pages
}

// More reads pages of a site already read, by their addresses, and adds them and their
// pictures to it. One that cannot be read is left out.
func (r *Reader) More(ctx context.Context, site *Site, addresses []string) []Page {
	ctx, cancel := context.WithTimeout(ctx, totalTime/2)
	defer cancel()
	home, err := url.Parse(site.Address)
	if err != nil {
		return nil
	}
	robots := r.robots(ctx, home)
	collect := newCollector(site)
	for _, picture := range site.Pictures {
		collect.pictures[picture.Address] = picture.ID
	}
	for mark, address := range site.Ways {
		if way, err := url.Parse(address); err == nil {
			collect.ways[key(way)] = mark
		}
	}
	before := len(site.Pages)
	addresses = slices.DeleteFunc(slices.Clone(addresses), func(address string) bool {
		next, err := url.Parse(address)
		return err != nil || siteHost(next) != siteHost(home) || !allowed(robots, next)
	})
	for some := range slices.Chunk(addresses, together) {
		for i, page := range r.several(ctx, some) {
			if page == nil || siteHost(page.URL) != siteHost(home) {
				continue
			}
			had := len(site.Pages)
			collect.page(page)
			if len(site.Pages) > had {
				// Under the address it was asked for, which is how a list knows it.
				site.Pages[had].Address = some[i]
			}
		}
	}
	return slices.Clone(site.Pages[before:])
}

func (r *Reader) tell(address string) {
	if r.Progress != nil {
		r.Progress(address)
	}
}

func unread(err error) error {
	var status *webfetch.StatusError
	switch {
	case errors.Is(err, webfetch.ErrRefused):
		return &Error{ProblemAddress, err}
	case errors.As(err, &status) && status.Status != http.StatusNotFound && status.Status < 500:
		return &Error{ProblemRefused, err}
	default:
		return &Error{ProblemUnreachable, err}
	}
}

func (r *Reader) robots(ctx context.Context, home *url.URL) *robotstxt.Group {
	page, err := r.client.Get(ctx, home.Scheme+"://"+home.Host+"/robots.txt", 512<<10)
	if err != nil {
		return nil
	}
	rules, err := robotstxt.FromBytes(page.Body)
	if err != nil {
		return nil
	}
	return rules.FindGroup(robotName)
}

func allowed(robots *robotstxt.Group, address *url.URL) bool {
	return robots == nil || robots.Test(cmpPath(address))
}

func cmpPath(address *url.URL) string {
	if address.EscapedPath() == "" {
		return "/"
	}
	return address.EscapedPath()
}

// sitemap lists the pages of sitemap.xml, following an index of sitemaps one level.
func (r *Reader) sitemap(ctx context.Context, home *url.URL, robots *robotstxt.Group) []*url.URL {
	type entry struct {
		Loc string `xml:"loc"`
	}
	type document struct {
		Pages []entry `xml:"url"`
		Maps  []entry `xml:"sitemap"`
	}
	read := func(address string) document {
		var doc document
		if page, err := r.client.Get(ctx, address, maxPageSize); err == nil {
			decoder := xml.NewDecoder(bytes.NewReader(page.Body))
			decoder.CharsetReader = charset.NewReaderLabel
			_ = decoder.Decode(&doc)
		}
		return doc
	}
	root := read(home.Scheme + "://" + home.Host + "/sitemap.xml")
	entries := root.Pages
	// Pages before posts, products and tags.
	slices.SortStableFunc(root.Maps, func(a, b entry) int {
		pages := func(e entry) int {
			if strings.Contains(strings.ToLower(e.Loc), "page") {
				return 0
			}
			return 1
		}
		return pages(a) - pages(b)
	})
	for _, sub := range root.Maps[:min(len(root.Maps), 3)] {
		if address, err := url.Parse(strings.TrimSpace(sub.Loc)); err == nil && siteHost(address) == siteHost(home) && allowed(robots, address) {
			entries = append(entries, read(address.String()).Pages...)
		}
	}
	var pages []*url.URL
	for _, item := range entries[:min(len(entries), 500)] {
		if address, err := url.Parse(strings.TrimSpace(item.Loc)); err == nil {
			pages = append(pages, address)
		}
	}
	return pages
}

var (
	never = regexp.MustCompile(`(?i)/(cart|basket|checkout|panier|login|log-in|signin|sign-in|signup|register|account|my-account|wp-admin|wp-login|wp-json|feed|tag|tags|category|categories|author|archive|archives|search|privacy|terms|cookie|legal|xmlrpc|cdn-cgi)(/|$|[-.])`)
	files = regexp.MustCompile(`(?i)\.(pdf|jpe?g|png|gif|webp|svg|zip|docx?|xlsx?|pptx?|mp[34]|mov|avi|css|js|xml|json|ics|rss)$`)
	dated = regexp.MustCompile(`/(19|20)\d\d(/|-)\d\d?`)
	// idle pages say little about who someone is, wherever they are kept.
	idle  = regexp.MustCompile(`(?i)job|career|vacanc|employment|audition|emploi|carriere|accessib|annual-report|rapport-annuel|sitemap|disclaimer|refund|shipping|policy|policies`)
	first = []*regexp.Regexp{
		regexp.MustCompile(`(?i)about|a-propos|apropos|qui-sommes|who-we-are|our-story|mission|sobre|ueber`),
		regexp.MustCompile(`(?i)service|what-we-do|work|portfolio|program|project|projet|offer|product|menu|class|event|concert|calendar|agenda|whats-on|season|treatment|therap|course|lesson|ministr|leistung`),
		regexp.MustCompile(`(?i)team|people|staff|equipe|board|artists|members|testimonial|review|impact|client`),
		regexp.MustCompile(`(?i)contact|visit|hours|location|donate|don$|support|join|volunteer|book|faq|pricing|tarif`),
		regexp.MustCompile(`(?i)news|blog|press|nouvelle|actualite|stories|article`),
	}
)

var languagePath = regexp.MustCompile(`(?i)^/([a-z]{2})(-[a-z]{2})?(/|$)`)

// translated reports whether a page is of the site in another language than its home page.
func translated(home, address *url.URL) bool {
	of := func(u *url.URL) string {
		if found := languagePath.FindStringSubmatch(u.EscapedPath()); found != nil {
			return strings.ToLower(found[1])
		}
		return ""
	}
	language := of(address)
	return language != "" && language != of(home) && slices.Contains(languages, language)
}

var languages = strings.Fields("en fr es de it pt nl pl ru uk ja zh ko ar he sv da fi nb no cs sk hu ro tr el vi th hi ca")

func worthReading(address *url.URL) bool {
	p := address.EscapedPath()
	return (address.Scheme == "http" || address.Scheme == "https") && !never.MatchString(p) && !files.MatchString(p) && len(p) < 200
}

// rank puts the pages that say who someone is before the rest, and short addresses before
// long ones.
func rank(address *url.URL) int {
	p := address.EscapedPath()
	depth := strings.Count(strings.Trim(p, "/"), "/")
	score := 60
	for i, pattern := range first {
		if pattern.MatchString(p) {
			score = i * 10
			break
		}
	}
	if dated.MatchString(p) {
		score += 40
	}
	if idle.MatchString(p) {
		score += 70
	}
	return score + depth*8
}

// collector gathers pages into a site, giving each picture one id however often it is shown.
type collector struct {
	site     *Site
	pictures map[string]string
	links    map[string]bool
	// menu holds the pages the site's own menu leads to; ways the marks given to its pages.
	menu     map[string]bool
	ways     map[string]string
	repeated map[string]int
	fonts    map[string]int
	colours  map[string]int
}

func newCollector(site *Site) *collector {
	return &collector{site: site, pictures: map[string]string{}, links: map[string]bool{}, menu: map[string]bool{}, ways: map[string]string{}, repeated: map[string]int{}, fonts: map[string]int{}, colours: map[string]int{}}
}

// page adds a page and returns the addresses it links to. A page that cannot be parsed, or
// is not HTML, adds nothing.
func (c *collector) page(answer *webfetch.Page) (found []*url.URL) {
	contentType := answer.Header.Get("Content-Type")
	if contentType != "" && !strings.Contains(contentType, "html") {
		return nil
	}
	text, err := charset.NewReader(bytes.NewReader(answer.Body), contentType)
	if err != nil {
		return nil
	}
	doc, err := goquery.NewDocumentFromReader(text)
	if err != nil {
		return nil
	}
	base := answer.URL
	if href, ok := doc.Find("base[href]").First().Attr("href"); ok {
		if parsed, err := base.Parse(href); err == nil {
			base = parsed
		}
	}
	page := Page{Address: answer.URL.String(), Title: squash(doc.Find("title").First().Text())}
	page.Description, _ = doc.Find(`meta[name="description"]`).Attr("content")
	page.Description = squash(page.Description)
	if c.site.Language == "" {
		lang, _ := doc.Find("html").Attr("lang")
		c.site.Language = strings.ToLower(strings.TrimSpace(lang))
	}
	doc.Find("style").Each(func(_ int, s *goquery.Selection) { c.look(s.Text()) })
	doc.Find("[style]").Each(func(_ int, s *goquery.Selection) {
		style, _ := s.Attr("style")
		c.look(style)
	})

	doc.Find("a[href]").Each(func(_ int, s *goquery.Selection) {
		href, _ := s.Attr("href")
		address, err := base.Parse(strings.TrimSpace(href))
		if err != nil {
			return
		}
		if siteHost(address) == siteHost(answer.URL) && address.Scheme != "mailto" && address.Scheme != "tel" {
			address.Fragment, address.RawQuery = "", ""
			found = append(found, address)
			if len(c.site.Pages) == 0 && s.Closest("nav,header,[role=navigation]").Length() > 0 {
				c.menu[key(address)] = true
			}
			return
		}
		c.link(s, address)
	})

	// The logo and its like are in the header, which is not read as text.
	doc.Find("header img, .logo img, img.logo, img[alt*=logo i]").Each(func(_ int, s *goquery.Selection) {
		if id := c.picture(s, base, page.Address, ""); id != "" && c.site.Logo == "" {
			c.site.Logo = id
		}
	})
	doc.Find("script,style,noscript,template,svg,iframe,object,embed,form,nav,header nav,[hidden],[aria-hidden=true]").Remove()
	body := doc.Find("main").First()
	if body.Length() == 0 || len(strings.Fields(body.Text())) < 20 {
		doc.Find("body > header, body > footer").Remove()
		body = doc.Find("body").First()
	}
	near := ""
	body.Find("h1,h2,h3,h4,img").Each(func(_ int, s *goquery.Selection) {
		if goquery.NodeName(s) != "img" {
			near = squash(s.Text())
			return
		}
		mark := ""
		if id := c.picture(s, base, page.Address, near); id != "" {
			mark = " ⟦" + id + "⟧ "
		}
		s.ReplaceWithHtml(mark)
	})
	body.Find("a").Each(func(_ int, s *goquery.Selection) {
		words := escape.EscapeString(s.Contents().Text())
		href, _ := s.Attr("href")
		if address, err := base.Parse(strings.TrimSpace(href)); err == nil && href != "" && !strings.HasPrefix(href, "#") {
			if mark := c.way(address, answer.URL); mark != "" {
				words += " ⟦" + mark + "⟧ "
			}
		}
		s.ReplaceWithHtml(words)
	})
	markup, err := body.Html()
	if err != nil {
		return found
	}
	markdown, err := htmltomarkdown.ConvertString(markup)
	if err != nil {
		return found
	}
	page.Text = strings.TrimSpace(blankLines.ReplaceAllString(markdown, "\n\n"))
	if runes := []rune(page.Text); len(runes) > maxText {
		page.Text = string(runes[:maxText])
	}
	same := func(other Page) bool { return other.Text == page.Text }
	if page.Text != "" && !slices.ContainsFunc(c.site.Pages, same) {
		c.site.Pages = append(c.site.Pages, page)
	}
	return found
}

var blankLines = regexp.MustCompile(`\n\s*\n\s*(\n\s*)*`)

// way is the mark of a page of the site that a text links to, or "" for a link that is not
// to one worth reading.
func (c *collector) way(address, from *url.URL) string {
	if siteHost(address) != siteHost(from) || address.Scheme != "https" && address.Scheme != "http" || !worthReading(address) || key(address) == key(from) || strings.Trim(address.Path, "/") == "" {
		return ""
	}
	if mark, ok := c.ways[key(address)]; ok {
		return mark
	}
	if len(c.ways) >= 400 {
		return ""
	}
	to := *address
	to.Fragment, to.RawQuery = "", ""
	mark := fmt.Sprintf("a%d", len(c.ways)+1)
	c.ways[key(address)] = mark
	if c.site.Ways == nil {
		c.site.Ways = map[string]string{}
	}
	c.site.Ways[mark] = to.String()
	return mark
}

func squash(text string) string { return strings.Join(strings.Fields(text), " ") }

func (c *collector) link(s *goquery.Selection, address *url.URL) {
	switch address.Scheme {
	case "https", "http", "mailto", "tel":
	default:
		return
	}
	if len(c.site.Links) >= 60 || c.links[address.String()] || len(address.String()) > 500 {
		return
	}
	label := squash(s.Text())
	if label == "" {
		label, _ = s.Attr("aria-label")
	}
	if label == "" {
		label = strings.TrimPrefix(address.Hostname(), "www.")
	}
	c.links[address.String()] = true
	c.site.Links = append(c.site.Links, Link{Label: squash(label), Address: address.String()})
}

var usable = regexp.MustCompile(`(?i)\.(svg|ico|avif|bmp|tiff?)$`)

// picture lists a picture and returns its id, or "" for one that cannot be used.
func (c *collector) picture(s *goquery.Selection, base *url.URL, page, near string) string {
	source := ""
	for _, name := range []string{"data-src", "data-lazy-src", "data-original", "src"} {
		if value, _ := s.Attr(name); value != "" && !strings.HasPrefix(value, "data:") {
			source = value
			break
		}
	}
	set, _ := s.Attr("srcset")
	if set == "" {
		set, _ = s.Attr("data-srcset")
	}
	small := ""
	if set != "" {
		source, small = widest(set, source), enough(set, 600)
	}
	address, err := base.Parse(strings.TrimSpace(source))
	if source == "" || err != nil || address.Scheme != "https" && address.Scheme != "http" || usable.MatchString(path.Ext(address.Path)) {
		return ""
	}
	if width, _ := s.Attr("width"); width != "" {
		if n, err := strconv.Atoi(width); err == nil && n > 0 && n < 48 {
			return "" // an icon or a counter
		}
	}
	name := address.String()
	if id, known := c.pictures[name]; known {
		c.repeated[id]++
		return id
	}
	if len(c.site.Pictures) >= MaxPictures {
		return ""
	}
	alt, _ := s.Attr("alt")
	id := fmt.Sprintf("p%d", len(c.site.Pictures)+1)
	c.pictures[name] = id
	if near, err := base.Parse(small); small == "" || err != nil || near.Scheme != address.Scheme || near.String() == name {
		small = ""
	} else {
		small = near.String()
	}
	c.site.Pictures = append(c.site.Pictures, Picture{ID: id, Address: name, Small: small, Wide: wideAs(set, source), Alt: clip(squash(alt), 200), Near: clip(near, 200), Page: page})
	return id
}

func clip(text string, most int) string {
	if runes := []rune(text); len(runes) > most {
		return string(runes[:most])
	}
	return text
}

// wideAs is the width a srcset gives for an address in it, or 0.
func wideAs(set, address string) int {
	for _, part := range strings.Split(set, ",") {
		if fields := strings.Fields(part); len(fields) == 2 && fields[0] == address {
			n, _ := strconv.Atoi(strings.TrimSuffix(fields[1], "w"))
			return n
		}
	}
	return 0
}

// enough is the narrowest picture of a srcset that is at least so many pixels wide, or "".
func enough(set string, width int) string {
	best, address := 0, ""
	for _, part := range strings.Split(set, ",") {
		fields := strings.Fields(part)
		if len(fields) != 2 || !strings.HasSuffix(fields[1], "w") {
			continue
		}
		if n, err := strconv.Atoi(strings.TrimSuffix(fields[1], "w")); err == nil && n >= width && (best == 0 || n < best) {
			best, address = n, fields[0]
		}
	}
	return address
}

// widest picks a picture of a srcset that is large enough and no larger than it need be.
func widest(set, otherwise string) string {
	best, width := otherwise, 0
	for _, candidate := range strings.Split(set, ",") {
		parts := strings.Fields(candidate)
		if len(parts) != 2 || strings.HasPrefix(parts[0], "data:") {
			continue
		}
		n, err := strconv.Atoi(strings.TrimSuffix(parts[1], "w"))
		if err != nil || !strings.HasSuffix(parts[1], "w") {
			continue
		}
		if n > width && (width < 1600 || n < width) {
			best, width = parts[0], n
		}
	}
	return best
}

var (
	fontRule   = regexp.MustCompile(`(?i)font-family\s*:\s*([^;}{]+)`)
	colourRule = regexp.MustCompile(`#[0-9a-fA-F]{6}\b`)
	plainFonts = regexp.MustCompile(`(?i)^(inherit|initial|unset|serif|sans-serif|monospace|cursive|system-ui|-apple-system|blinkmacsystemfont|arial|helvetica.*|times.*|georgia|segoe ui|roboto|var\(.*|.*icon.*|.*awesome.*|.*emoji.*)$`)
)

func (c *collector) look(css string) {
	if len(css) > 400_000 {
		css = css[:400_000]
	}
	for _, rule := range fontRule.FindAllStringSubmatch(css, -1) {
		name := strings.Trim(strings.TrimSpace(strings.Split(rule[1], ",")[0]), `"' `)
		if name != "" && len(name) < 60 && !plainFonts.MatchString(name) {
			c.fonts[name]++
		}
	}
	for _, colour := range colourRule.FindAllString(css, -1) {
		c.colours[strings.ToLower(colour)]++
	}
}

func commonest(counts map[string]int, most int) []string {
	names := make([]string, 0, len(counts))
	for name := range counts {
		names = append(names, name)
	}
	slices.SortFunc(names, func(a, b string) int {
		if counts[a] != counts[b] {
			return counts[b] - counts[a]
		}
		return strings.Compare(a, b)
	})
	return names[:min(len(names), most)]
}

func (c *collector) finish() {
	c.site.Fonts, c.site.Colours = commonest(c.fonts, 6), commonest(c.colours, 16)
}
