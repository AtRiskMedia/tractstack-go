package press

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/application/services"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/media"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/sitereader"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
	"github.com/chai2010/webp"
	"github.com/disintegration/imaging"
)

const (
	// maxSeen pictures are shown to the model. The rest are most often one to a person or an
	// article.
	maxSeen      = 30
	plansAtOnce  = 4
	smallPicture = 560
	fullPicture  = 1600
)

// ask makes one call and reads the answer into into.
func (s *Service) ask(t *tenant.Context, call services.LLMCall, into any) (*services.LLMResult, int64, error) {
	current := *t
	current.Config = t.CurrentConfig()
	result, err := s.llm.Complete(&current, call)
	if err != nil {
		return nil, 0, err
	}
	if into != nil {
		if err := json.Unmarshal([]byte(result.Content), into); err != nil {
			return nil, result.Cost, &services.LLMError{Kind: services.LLMFailed, Vendor: result.Vendor, Detail: "not the shape asked for: " + err.Error()}
		}
	}
	return result, result.Cost, nil
}

func (s *Service) today() string { return s.now().Format("2 January 2006") }

// run takes the steps in order; each gives at once what it gave before.
func (s *Service) run(t *tenant.Context, b *build) error {
	if b.source.Kind == "suitcase" {
		return nil
	}
	if err := s.do(t, b, "read", false, b.source, func() (any, int64, error) {
		read, err := s.read(t, b)
		return read, 0, err
	}); err != nil {
		return err
	}
	var read readResult
	b.whatWasRead(&read)

	// What needs only the words does not wait for the pictures.
	var understood, listed error
	var both sync.WaitGroup
	both.Go(func() {
		first := min(len(read.Site.Pictures), maxSeen)
		copies := func(name string, some []sitereader.Picture) error {
			return s.do(t, b, name, false, read.Site.Address, func() (any, int64, error) {
				return s.copyPictures(t, b, &read, some), 0, nil
			})
		}
		_ = copies("pictures", read.Site.Pictures[:first])
		both.Go(func() { _ = copies("pictures:rest", read.Site.Pictures[first:]) })
		var seen readResult
		b.whatWasRead(&seen)
		understood = s.do(t, b, "understand", false, []any{b.source, read.Site}, func() (any, int64, error) {
			return s.understand(t, b, &seen)
		})
	})
	both.Go(func() {
		listed = s.do(t, b, "lists", false, []any{b.source, read.Site}, func() (any, int64, error) {
			if b.source.Kind == "youtube" {
				return cutLists(nil, &read), 0, nil
			}
			return s.lists(t, &read)
		})
		if listed == nil {
			lists := &Lists{}
			b.result("lists", lists)
			listed = s.do(t, b, "more", false, lists, func() (any, int64, error) { return s.more(b, &read, lists) })
		}
		found := b.lists()
		if err := s.do(t, b, "who", false, []any{read.Site.Address, found}, func() (any, int64, error) {
			return s.who(t, found, &read)
		}); err != nil {
			// Magic paths are a bonus. The draft stands without them.
			s.logger.System().Warn("Nobody is known to come", "tenantId", t.TenantID, "build", b.id, "error", err)
		}
	})
	both.Wait()
	if understood != nil {
		return understood
	}
	if listed != nil {
		// Without them the draft is made as a site with none.
		s.logger.System().Warn("No lists were found", "tenantId", t.TenantID, "build", b.id, "error", listed)
	}

	read.Pictures = nil
	b.whatWasRead(&read)
	study := b.study()
	lists := b.lists()

	if err := s.do(t, b, "cards", false, []any{study, lists}, func() (any, int64, error) {
		return s.deal(t, b, study, lists, &read)
	}); err != nil {
		return err
	}
	deck, _ := b.deck()
	if !b.asked() {
		if slices.ContainsFunc(deck.Cards, func(card Dealt) bool { return card.Recipe != recipeHome && card.On }) {
			// The author looks at the cards first. Nothing more is spent until they say so.
			return nil
		}
		if err := s.put(t, b, "build", step{State: done}); err != nil {
			return err
		}
	}

	b.mu.Lock()
	redo := b.again["plan"]
	delete(b.again, "plan")
	b.mu.Unlock()
	if err := s.do(t, b, "plan", redo, planInputs(study, b.site), func() (any, int64, error) {
		return s.plan(t, b, study, deck, lists, &read)
	}); err != nil {
		return err
	}
	var home Plan
	b.result("plan", &home)

	// The other pages are planned at the same time, each knowing the look and what Home says.
	pages, of := deck.pages()
	errs := make([]error, len(pages))
	var all sync.WaitGroup
	gate := make(chan struct{}, plansAtOnce)
	for i, page := range pages {
		if recipeOf(of[i]).block != "" {
			continue
		}
		all.Go(func() {
			gate <- struct{}{}
			defer func() { <-gate }()
			errs[i] = s.do(t, b, "plan:"+page.Key, redo, []any{study, home.Look, page}, func() (any, int64, error) {
				return s.planPage(t, b, study, deck, home, page, of[i], lists, &read)
			})
			b.touch()
		})
	}
	all.Go(func() { _ = s.paths(t, b, study, deck, lists, &read) })
	all.Wait()
	return errors.Join(errs...)
}

func planInputs(study Study, site OnSite) any {
	site.Asks = nil
	return []any{study, site}
}

// reader reads a website, and tells the build of each page as it is asked for.
func (s *Service) reader(b *build) *sitereader.Reader {
	reader := sitereader.New(s.fetcher(20 * time.Second))
	reader.Progress = func(address string) {
		b.mu.Lock()
		b.reading = append(b.reading, address)
		b.version++
		b.mu.Unlock()
	}
	return reader
}

// read gets the source, and copies its pictures.
func (s *Service) read(t *tenant.Context, b *build) (*readResult, error) {
	read := &readResult{Pictures: []StoredPicture{}}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	switch b.source.Kind {
	case "youtube":
		query, isChannel, err := sitereader.ChannelQuery(b.source.Address)
		if err != nil {
			return nil, err
		}
		if !isChannel {
			return nil, &sitereader.Error{Problem: sitereader.ProblemAddress, Err: errors.New("not a channel")}
		}
		channel, ask, err := s.channel(ctx, t, query)
		if err != nil {
			return nil, err
		}
		read.Site, read.Videos, err = channel.Read(ctx, ask)
		if err != nil {
			return nil, err
		}
		if handle := query.Get("forHandle"); !ask.Has("forHandle") && handle != "" && !strings.HasSuffix(strings.ToLower(read.Site.Address), "/"+strings.ToLower(handle)) {
			return nil, errNotAChannel
		}
	case "website":
		site, err := s.reader(b).Read(ctx, b.source.Address)
		if err != nil {
			return nil, err
		}
		read.Site = site
	case "words":
		read.Site = &sitereader.Site{Pages: []sitereader.Page{{Text: b.source.Words}}}
	case "answers":
		asked := []string{"What we do, and for whom", "What a visitor should do", "What people should know about us"}
		var text strings.Builder
		for i, answer := range b.source.Answers {
			fmt.Fprintf(&text, "%s:\n%s\n\n", asked[i], strings.TrimSpace(answer))
		}
		read.Site = &sitereader.Site{}
		for _, address := range b.source.Videos {
			if video, ok := s.video(ctx, address); ok {
				picture := fmt.Sprintf("p%d", len(read.Site.Pictures)+1)
				read.Site.Pictures = append(read.Site.Pictures, sitereader.Picture{ID: picture, Address: "https://i.ytimg.com/vi/" + video.ID + "/mqdefault.jpg", Alt: "Still from " + video.Title, Near: video.Title})
				video.Picture = picture
				read.Videos = append(read.Videos, video)
				fmt.Fprintf(&text, "Video %s: %s ⟦%s⟧\n", video.ID, video.Title, picture)
			}
		}
		read.Site.Pages = []sitereader.Page{{Text: text.String()}}
	}
	return read, nil
}

// whatWasRead is the source, with as many of its pictures as are copied.
func (b *build) whatWasRead(read *readResult) bool {
	if !b.result("read", read) {
		return false
	}
	for _, name := range []string{"pictures", "pictures:rest"} {
		var copied []StoredPicture
		if b.result(name, &copied) {
			read.Pictures = append(read.Pictures, copied...)
		}
	}
	return true
}

// channel is how a channel can be read here: with a key, or the site's own channel by its
// connection, asked for by its id so that a stranger's handle is not looked up. A site
// with neither cannot read one.
func (s *Service) channel(ctx context.Context, t *tenant.Context, query url.Values) (*sitereader.Channel, url.Values, error) {
	reader := sitereader.NewChannel(strings.TrimSpace(t.CurrentConfig().YouTubeAPIKey))
	if s.channelBase != "" {
		reader.Base = s.channelBase
	}
	if reader.Key != "" {
		return reader, query, nil
	}
	if s.youtube == nil || !s.youtube.IsConfigured(t) {
		return nil, nil, errNotAChannel
	}
	id, token, err := s.youtube.OwnChannel(ctx, t)
	if err != nil {
		return nil, nil, errNotAChannel
	}
	if asked := query.Get("id"); asked != "" && asked != id || query.Has("forUsername") {
		return nil, nil, errNotAChannel
	}
	reader.Token = token
	return reader, url.Values{"id": {id}}, nil
}

// ChannelsHere says whether this site can read a channel, and whether only its own.
func (s *Service) ChannelsHere(t *tenant.Context) string {
	switch {
	case strings.TrimSpace(t.CurrentConfig().YouTubeAPIKey) != "":
		return "any"
	case s.youtube != nil && s.youtube.IsConfigured(t):
		return "own"
	}
	return "none"
}

// video looks a video up by the open way YouTube offers for it: its title and no more.
func (s *Service) video(ctx context.Context, address string) (sitereader.Video, bool) {
	parsed, err := url.Parse(strings.TrimSpace(address))
	if err != nil {
		return sitereader.Video{}, false
	}
	id := parsed.Query().Get("v")
	if host := strings.TrimPrefix(parsed.Hostname(), "www."); host == "youtu.be" {
		id = strings.Trim(parsed.Path, "/")
	} else if host != "youtube.com" && host != "m.youtube.com" {
		return sitereader.Video{}, false
	} else if rest, ok := strings.CutPrefix(parsed.Path, "/shorts/"); ok {
		id = strings.Trim(rest, "/")
	}
	if len(id) != 11 || strings.ContainsFunc(id, func(r rune) bool {
		return !(r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r == '-' || r == '_')
	}) {
		return sitereader.Video{}, false
	}
	page, err := s.fetcher(10*time.Second).Get(ctx, "https://www.youtube.com/oembed?format=json&url="+url.QueryEscape("https://www.youtube.com/watch?v="+id), 64<<10)
	if err != nil {
		return sitereader.Video{}, false
	}
	var about struct {
		Title string `json:"title"`
	}
	if json.Unmarshal(page.Body, &about) != nil || about.Title == "" {
		return sitereader.Video{}, false
	}
	return sitereader.Video{ID: id, Title: about.Title}, true
}

func readCode(err error) string {
	var unread *sitereader.Error
	switch {
	case errors.As(err, &unread):
		return "read:" + string(unread.Problem)
	case errors.Is(err, errNotAChannel):
		return "read:no-channel"
	case errors.Is(err, sitereader.ErrChannelQuota):
		return "read:quota"
	case errors.Is(err, sitereader.ErrChannelKey):
		return "read:channel-key"
	}
	return "failed"
}

// onePicture lets one large picture be opened at a time: it can take 160 MB.
var onePicture sync.Mutex

// copyPicture fetches a picture and keeps it no wider than width.
func (s *Service) copyPicture(ctx context.Context, address, path string, width int) (size image.Point, err error) {
	page, err := s.fetcher(15*time.Second).Get(ctx, address, media.MaxImageBytes)
	if err != nil {
		return size, err
	}
	if _, err := media.CheckDownloadedImage(page.Body); err != nil {
		return size, err
	}
	if config, _, err := image.DecodeConfig(bytes.NewReader(page.Body)); err != nil || config.Width*config.Height > 3_000_000 {
		onePicture.Lock()
		defer onePicture.Unlock()
	}
	return shrink(page.Body, path, width)
}

func shrink(raw []byte, path string, width int) (size image.Point, err error) {
	picture, err := imaging.Decode(strings.NewReader(string(raw)), imaging.AutoOrientation(true))
	if err != nil {
		return size, err
	}
	size = picture.Bounds().Size()
	if size.X > width {
		// A picture much larger than it is wanted is first made smaller the quick way.
		if size.X > 4*width {
			picture = imaging.Resize(picture, 2*width, 0, imaging.Box)
		}
		picture = imaging.Resize(picture, width, 0, imaging.Lanczos)
	}
	var file *os.File
	if file, err = os.OpenFile(path, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600); err != nil {
		return size, err
	}
	err = webp.Encode(file, picture, &webp.Options{Quality: 82})
	return size, errors.Join(err, file.Close())
}

// copyPictures keeps a small copy of each picture, for the model to look at and the cards to
// show. One that cannot be had, or is hardly a picture, is left out.
func (s *Service) copyPictures(t *tenant.Context, b *build, read *readResult, some []sitereader.Picture) []StoredPicture {
	copied := []StoredPicture{}
	if len(some) == 0 {
		return copied
	}
	where := folder(t.TenantID, b.id)
	if err := os.MkdirAll(where, 0o700); err != nil {
		s.logger.System().Error("Could not make a draft's folder", "tenantId", t.TenantID, "error", err)
		return copied
	}
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	sizes := make([]image.Point, len(some))
	gate := make(chan struct{}, 12)
	var fetching sync.WaitGroup
	for i, picture := range some {
		fetching.Go(func() {
			gate <- struct{}{}
			defer func() { <-gate }()
			address := picture.Address
			if picture.Small != "" {
				// The full one is fetched for a page that uses it, not to be looked at.
				address = picture.Small
			}
			path := filepath.Join(where, picture.ID+".webp")
			size, err := s.copyPicture(ctx, address, path, smallPicture)
			if err == nil && picture.Small != "" && picture.Wide > size.X && size.X > 0 {
				size = image.Pt(picture.Wide, size.Y*picture.Wide/size.X)
			}
			if err != nil || size.X < 160 && picture.ID != read.Site.Logo {
				_ = os.Remove(path)
				return
			}
			sizes[i] = size
		})
	}
	fetching.Wait()
	for i, picture := range some {
		if sizes[i].X > 0 {
			copied = append(copied, StoredPicture{ID: picture.ID, Width: sizes[i].X, Height: sizes[i].Y, Alt: picture.Alt, Near: picture.Near, From: picture.Address, Page: picture.Page})
		}
	}
	return copied
}

// understand works out who these people are, from the text and the pictures.
func (s *Service) understand(t *tenant.Context, b *build, read *readResult) (any, int64, error) {
	links, _ := json.Marshal(read.Site.Links)
	call := services.LLMCall{
		System: understandPrompt(s.today()), Effort: "low", MaxTokens: 24_000, Timeout: 3 * time.Minute,
		Schema: understandSchema, SchemaName: "study",
		User: fmt.Sprintf("<source address=%q>\n%s</source>\nLinks found: %s\nFonts and colours named in its styles, commonest first: %s; %s. Its logo: %s", read.Site.Address, sourceText(read.Site.Pages), links, strings.Join(read.Site.Fonts, ", "), strings.Join(read.Site.Colours, " "), read.Site.Logo),
	}
	if b.source.Type != "" {
		call.User += "\nThe owner says what kind of site it is to be: " + b.source.Type
	}
	for _, picture := range read.Pictures {
		if data, err := os.ReadFile(filepath.Join(folder(t.TenantID, b.id), picture.ID+".webp")); err == nil {
			call.Pictures = append(call.Pictures, services.LLMPicture{Label: "[" + picture.ID + "]", Type: "image/webp", Data: base64.StdEncoding.EncodeToString(data)})
		}
	}
	// What it finds is shown as it finds it: the first draft of a card takes a while.
	call.OnText = func(soFar string) {
		found := factsSoFar(soFar)
		b.mu.Lock()
		if len(found) > len(b.found) {
			b.found = found
			b.version++
		}
		b.mu.Unlock()
	}
	var study Study
	_, cost, err := s.ask(t, call, &study)
	if err != nil {
		return nil, cost, err
	}
	found := len(study.Facts)
	study.Facts = proveFacts(study.Facts, read.Site.Pages)
	s.logger.System().Info("Read who a draft is for", "tenantId", t.TenantID, "build", b.id, "facts", len(study.Facts), "notProved", found-len(study.Facts))
	known := map[string]bool{}
	for _, link := range read.Site.Links {
		known[link.Address] = true
	}
	for _, page := range read.Site.Pages {
		known[page.Address] = true
	}
	study.Destinations = slices.DeleteFunc(study.Destinations, func(link Link) bool { return !known[link.Href] && !written(link.Href, read.Site.Pages) })
	study.Language = strings.ToLower(strings.TrimSpace(study.Language))
	if len(baseLanguage(study.Language)) != 2 {
		study.Language = "en"
	}
	if b.source.Type != "" {
		study.Type = b.source.Type
	}
	if strings.TrimSpace(study.Name) == "" || len(study.Facts) == 0 {
		return nil, cost, &sitereader.Error{Problem: sitereader.ProblemEmpty, Err: errors.New("nothing to go on")}
	}
	return study, cost, nil
}

// written reports whether a mailto:, tel: or https: address is spelled out in the text.
func written(href string, pages []sitereader.Page) bool {
	plain := strings.TrimPrefix(href, "mailto:")
	digits := func(s string) string {
		return strings.Map(func(r rune) rune {
			if r >= '0' && r <= '9' {
				return r
			}
			return -1
		}, s)
	}
	if number, ok := strings.CutPrefix(href, "tel:"); ok {
		n := digits(number)
		return len(n) >= 7 && slices.ContainsFunc(pages, func(page sitereader.Page) bool { return strings.Contains(digits(page.Text), n) })
	}
	return (plain != href || strings.HasPrefix(href, "https://")) && len(plain) > 5 && slices.ContainsFunc(pages, func(page sitereader.Page) bool { return strings.Contains(page.Text, plain) })
}

// card is what the author changed.
func (b *build) card() Card {
	var card Card
	b.result("card", &card)
	return card
}

// study is who they are, with what the author put right.
func (b *build) study() Study {
	var study Study
	b.result("understand", &study)
	card := b.card()
	if card.Name != nil {
		study.Name = *card.Name
	}
	if card.OneLine != nil {
		study.OneLine = *card.OneLine
	}
	if card.Language != nil {
		study.Language = *card.Language
	}
	return study
}

func (b *build) rules(study Study, deck Deck, lists *Lists, read *readResult) planRules {
	rules := planRules{lists: lists, blocks: deck.blocks(lists), menu: deck.menu(), slugs: map[string]bool{"/": true}, facts: map[string]bool{}, pictures: map[string]bool{}, hrefs: map[string]bool{}, videos: map[string]bool{}}
	for _, fact := range study.Facts {
		rules.facts[fact.ID] = true
	}
	for _, picture := range read.Pictures {
		rules.pictures[picture.ID] = true
	}
	for _, link := range study.Destinations {
		rules.hrefs[link.Href] = true
	}
	for _, video := range read.Videos {
		rules.videos[video.ID] = true
		rules.hrefs["https://www.youtube.com/watch?v="+video.ID] = true
	}
	pages, of := deck.pages()
	rules.placed = map[string]bool{}
	for i, page := range pages {
		rules.slugs["/"+page.Slug], rules.placed[of[i]] = true, true
	}
	return rules
}

func pictureSizes(read *readResult) string {
	sizes := map[string]string{}
	for _, picture := range read.Pictures {
		sizes[picture.ID] = fmt.Sprintf("%dx%d", picture.Width, picture.Height)
	}
	raw, _ := json.Marshal(sizes)
	return string(raw)
}

// plan sets the look and the pages. Its first sections are handed on while it writes.
func (s *Service) plan(t *tenant.Context, b *build, study Study, deck Deck, lists *Lists, read *readResult) (any, int64, error) {
	keep := ""
	if b.site.InUse {
		keep = "the colours are " + strings.Join(strings.Split(b.site.Colours, ","), " ") + "."
		if b.site.Fonts != "" {
			keep += " The typefaces are " + b.site.Fonts + "."
		}
	}
	blocks := deck.blocks(lists)
	kinds := s.paneKinds(b, read, blocks)
	brief, _ := json.Marshal(study)
	call := services.LLMCall{
		System: planPrompt(s.today(), languageName(study.Language), keep), Plan: true, Effort: "low", Think: true, MaxTokens: 32_000, Timeout: 4 * time.Minute,
		Schema: planSchema(kinds, blocks), SchemaName: "plan",
		User: fmt.Sprintf("<brief>\n%s\n</brief>\nPicture sizes: %s\nKinds of pane offered: %s\nThe other pages of the site, which have the room for what Home only points to:\n%s\n%s", brief, pictureSizes(read), strings.Join(kinds, ", "), deck.told(), lists.told(blocks)),
	}
	rules := b.rules(study, deck, lists, read)
	shown := 0
	call.OnText = func(soFar string) {
		// A section can have finished only where a brace was just closed.
		if !strings.Contains(soFar[max(0, len(soFar)-12):], "}") {
			return
		}
		plan, ok := half(soFar)
		count := 0
		for _, page := range plan.Pages {
			count += len(page.Panes)
		}
		if !ok || count <= shown {
			return
		}
		shown = count
		rules.tidy(&plan)
		b.mu.Lock()
		b.partial = &plan
		b.version++
		b.mu.Unlock()
	}
	var plan Plan
	ask := func() (int64, error) {
		plan = Plan{}
		_, cost, err := s.ask(t, call, &plan)
		if err == nil && (len(plan.Pages) == 0 || len(plan.Pages[0].Panes) == 0) {
			err = &services.LLMError{Kind: services.LLMFailed, Detail: "a plan with no pages"}
		}
		return cost, err
	}
	defer func() {
		b.mu.Lock()
		b.partial = nil
		b.mu.Unlock()
	}()
	cost, err := ask()
	if err != nil {
		return nil, cost, err
	}
	if in := languageOf(planWords(plan)); in != "" && in != baseLanguage(study.Language) {
		call.User += fmt.Sprintf("\nA first plan was written in %s and sent back. Every word a visitor reads must be in %s.", languageName(in), languageName(study.Language))
		call.OnText = nil
		more, err := ask()
		cost += more
		if err != nil {
			return nil, cost, err
		}
	}
	rules.tidy(&plan)
	if b.site.InUse {
		plan.Look.Fonts = ""
	}
	return plan, cost, nil
}

// paneKinds are the kinds of pane a page of this draft may have.
func (s *Service) paneKinds(b *build, read *readResult, blocks []string) []string {
	kinds := []string{"creative"}
	if len(read.Videos) > 0 {
		kinds = append(kinds, "video")
	}
	return append(append(kinds, blocks...), b.site.Blocks...)
}

// planPage plans a page besides Home, from its own part of the source.
func (s *Service) planPage(t *tenant.Context, b *build, study Study, deck Deck, home Plan, page DealtPage, of string, lists *Lists, read *readResult) (any, int64, error) {
	blocks := deck.blocks(lists)
	kinds := s.paneKinds(b, read, blocks)
	brief, _ := json.Marshal(study)
	look, _ := json.Marshal(home.Look)
	said := make([]string, len(home.Pages[0].Panes))
	for i, pane := range home.Pages[0].Panes {
		said[i] = "- " + pane.Heading
	}
	about := aboutPage(page, of, lists, b.sourcePages(read))
	call := services.LLMCall{
		System: pagePrompt(s.today(), languageName(study.Language)), Effort: "low", Think: true, MaxTokens: 12_000, Timeout: 3 * time.Minute,
		Schema: pageSchema(kinds, blocks), SchemaName: "page",
		User: fmt.Sprintf("<page>name %q, address /%s. What it does for a visitor: %s</page>\n<brief>\n%s\n</brief>\n<source>\n%s</source>\n<look>%s</look>\nHome already says:\n%s\nThe site's pages:\n%s\nPicture sizes: %s\nKinds of pane offered: %s\n%s",
			page.Name, page.Slug, page.What, brief, about, look, strings.Join(said, "\n"), deck.told(), pictureSizes(read), strings.Join(kinds, ", "), lists.told(blocks)),
	}
	var total int64
	for try := 0; ; try++ {
		var planned Page
		_, cost, err := s.ask(t, call, &planned)
		total += cost
		if err != nil {
			return nil, total, err
		}
		if len(planned.Panes) == 0 {
			return nil, total, &services.LLMError{Kind: services.LLMFailed, Detail: "a page with no sections"}
		}
		if in := languageOf(planWords(Plan{Pages: []Page{planned}})); in != "" && in != baseLanguage(study.Language) && try == 0 {
			call.User += fmt.Sprintf("\nA first plan was written in %s and sent back. Every word a visitor reads must be in %s.", languageName(in), languageName(study.Language))
			continue
		}
		b.rules(study, deck, lists, read).page(&planned, page, home.Look, b.sourcePages(read))
		if len(planned.Panes) == 0 {
			return nil, total, &services.LLMError{Kind: services.LLMFailed, Detail: "a page with nothing of its own"}
		}
		return planned, total, nil
	}
}

// sourcePages is all that was read, with the pages read later for the lists.
func (b *build) sourcePages(read *readResult) []sitereader.Page { return read.Site.Pages }

// told lists the pages of the site for a model that plans one of them.
func (deck Deck) told() string {
	var told strings.Builder
	pages, _ := deck.pages()
	for _, page := range pages {
		fmt.Fprintf(&told, "- %s at /%s: %s\n", page.Name, page.Slug, page.What)
	}
	if told.Len() == 0 {
		return "none: this is the whole site"
	}
	return told.String()
}

// told lists what the blocks offered can show.
func (lists *Lists) told(blocks []string) string {
	if len(blocks) == 0 {
		return ""
	}
	var told strings.Builder
	told.WriteString("What the list panes can show:\n")
	for _, kind := range blocks {
		items := *lists.of(kind)
		fmt.Fprintf(&told, "- %s, %d: ", kind, len(items))
		for i, item := range items[:min(len(items), 24)] {
			if i > 0 {
				told.WriteString("; ")
			}
			told.WriteString(item.Title)
			if beside := squash(item.Role + " " + item.When); beside != "" {
				fmt.Fprintf(&told, " (%s)", beside)
			}
		}
		told.WriteString("\n")
	}
	return told.String()
}

// factsSoFar reads the facts out of an answer that is still being written.
func factsSoFar(soFar string) []string {
	found := []string{}
	for _, match := range factWritten.FindAllStringSubmatch(soFar, -1) {
		var fact string
		if json.Unmarshal([]byte(`"`+match[1]+`"`), &fact) == nil {
			found = append(found, fact)
		}
	}
	return found
}

var factWritten = regexp.MustCompile(`"fact"\s*:\s*"((?:[^"\\]|\\.)*)"`)

func planWords(plan Plan) string {
	var words []string
	for _, page := range plan.Pages {
		words = append(words, page.Title, page.Description)
		for _, pane := range page.Panes {
			words = append(append(words, pane.Heading), pane.Points...)
		}
	}
	return strings.Join(words, "\n")
}

type whoResult struct {
	Kinds     []Visitor `json:"kinds"`
	Candidate bool      `json:"candidate"`
}

// who asks who really comes, and holds the answer to the source.
func (s *Service) who(t *tenant.Context, lists *Lists, read *readResult) (any, int64, error) {
	links, _ := json.Marshal(read.Site.Links)
	all := slices.Clone(listKinds)
	var listed struct {
		Visitors []Visitor `json:"visitors"`
	}
	_, cost, err := s.ask(t, services.LLMCall{
		System: whoComesPrompt, Effort: "low", Think: true, MaxTokens: 12_000, Timeout: 2 * time.Minute, Schema: whoComesSchema, SchemaName: "visitors",
		User: fmt.Sprintf("Today is %s.\n<source>\n%s</source>\nLinks out of the site: %s\n%s", s.today(), sourceText(read.Site.Pages), links, lists.told(slices.DeleteFunc(all, func(kind string) bool { return len(*lists.of(kind)) == 0 }))),
	}, &listed)
	if err != nil {
		return nil, cost, err
	}
	known := map[string]bool{}
	for _, link := range siteLinks(read) {
		known[link.Href] = true
	}
	kinds := whoComes(listed.Visitors, read.Site.Pages, lists, func(href string) bool { return known[href] || written(href, read.Site.Pages) })
	return whoResult{Kinds: kinds, Candidate: len(kinds) >= 2}, cost, nil
}

func siteLinks(read *readResult) []Link {
	links := []Link{}
	for _, link := range read.Site.Links {
		links = append(links, Link{Label: link.Label, Href: link.Address})
	}
	return links
}

// kinds is who comes, and whether they are to have paths: by the author's word where it
// was given, else by the rule.
func (b *build) kinds() (kinds []Visitor, candidate, byAuthor bool) {
	if card := b.card(); card.Visitors != nil {
		speaks := 0
		for _, kind := range *card.Visitors {
			if kind.Line != "" || kind.answered() {
				speaks++
			}
		}
		return *card.Visitors, speaks >= 2 && speaks == len(*card.Visitors), true
	}
	var who whoResult
	b.result("who", &who)
	return who.Kinds, who.Candidate, false
}

// paths writes the question and its sections, or takes them away when who comes no longer
// calls for them.
func (s *Service) paths(t *tenant.Context, b *build, study Study, deck Deck, lists *Lists, read *readResult) error {
	kinds, candidate, _ := b.kinds()
	var plan Plan
	if !b.result("plan", &plan) {
		return nil
	}
	off := slices.ContainsFunc(deck.Cards, func(card Dealt) bool { return card.Recipe == recipePaths && !card.On })
	if !candidate || off || baseLanguage(study.Language) != "en" {
		if b.get("paths").State == "" {
			return nil
		}
		return s.put(t, b, "paths", step{Fingerprint: "none", State: done, Result: json.RawMessage(`null`)})
	}
	return s.do(t, b, "paths", true, []any{kinds, plan.Look, plan.Pages[0], b.site.Asks, deck.menu()}, func() (any, int64, error) {
		who, _ := json.Marshal(kinds)
		home, _ := json.Marshal(plan.Pages[0])
		look, _ := json.Marshal(plan.Look)
		blocks := deck.blocks(lists)
		call := services.LLMCall{
			System: pathsPrompt(s.today(), b.site.Asks), Plan: true, Effort: "low", Think: true, MaxTokens: 20_000, Timeout: 3 * time.Minute, Schema: pathsSchema(blocks), SchemaName: "paths",
			User: fmt.Sprintf("Who they are: %s: %s\nHow they sound: %s\nWhere a link may go: %s\n<visitors>%s</visitors>\n<source>\n%s</source>\n<home>%s</home>\n<look>%s</look>\nPictures: %s\n%s",
				study.Name, study.OneLine, study.Voice.Sounds, linkList(append(slices.Clone(study.Destinations), siteLinks(read)...), deck), who, citedPages(kinds, read), home, look, pictureList(study, read), lists.told(blocks)),
		}
		var total int64
		for try := 0; ; try++ {
			var written Paths
			_, cost, err := s.ask(t, call, &written)
			total += cost
			if err != nil {
				return nil, total, err
			}
			problem := b.rules(study, deck, lists, read).paths(&written, kinds, plan.Look, read)
			if problem == "" {
				return written, total, nil
			}
			if try > 0 {
				return nil, total, &services.LLMError{Kind: services.LLMRefused, Detail: problem}
			}
			call.User += "\nA first try was sent back: " + problem
		}
	})
}

// citedPages are the pages that what a visitor needs was found on, whole: the particulars
// they would otherwise have to hunt for stand beside it.
func citedPages(kinds []Visitor, read *readResult) string {
	cited := map[string]bool{}
	for _, kind := range kinds {
		cited[kind.Href] = true
		for _, need := range kind.Needs {
			for _, said := range need.Found {
				cited[said.From] = true
			}
		}
	}
	var pages strings.Builder
	for _, page := range read.Site.Pages {
		if cited[page.Address] && pages.Len() < 60_000 {
			fmt.Fprintf(&pages, "=== PAGE %s\n%s\n\n", page.Address, clipText(page.Text, 9_000))
		}
	}
	return pages.String()
}

// authorsLine is a fact in the author's own words. It needs no proof in the source.
func authorsLine(visitor, line string) Fact {
	return Fact{ID: "a-" + visitor, Fact: line, Quote: line, Kind: "fact", From: "author"}
}

func linkList(destinations []Link, deck Deck) string {
	links := slices.Clone(destinations)
	pages, _ := deck.pages()
	for _, page := range pages {
		links = append(links, Link{Label: page.Name, Href: "/" + page.Slug})
	}
	raw, _ := json.Marshal(links)
	return string(raw)
}

func pictureList(study Study, read *readResult) string {
	raw, _ := json.Marshal(study.Pictures)
	return string(raw) + " sizes " + pictureSizes(read)
}

// paths puts what was written right, and says what is wrong with it if it cannot be.
func (rules planRules) paths(written *Paths, kinds []Visitor, look Look, read *readResult) string {
	for _, link := range siteLinks(read) {
		rules.hrefs[link.Href] = true
	}
	numbers := numbersIn(read.Site.Pages)
	written.Question = strings.TrimSpace(strings.Map(func(r rune) rune {
		if strings.ContainsRune("()|", r) {
			return -1
		}
		return r
	}, written.Question))
	if written.Question == "" {
		return "there was no question."
	}
	ordered := make([]Path, 0, len(kinds))
	seen := map[string]bool{}
	for _, kind := range kinds {
		at := slices.IndexFunc(written.Paths, func(path Path) bool { return path.Visitor == kind.Key })
		if at < 0 {
			return "there was nothing for the visitor " + kind.Key + "."
		}
		path := written.Paths[at]
		path.Answer = strings.Join(strings.Fields(strings.Map(func(r rune) rune {
			switch r {
			case '\'', '’', '.', ',':
				return -1
			}
			return r
		}, path.Answer)), " ")
		if !answerPattern.MatchString(path.Answer) || len(path.Answer) > 60 || seen[strings.ToLower(path.Answer)] {
			return fmt.Sprintf("the answer %q may hold only letters, digits and single spaces, start with a letter, and be unlike the others.", path.Answer)
		}
		seen[strings.ToLower(path.Answer)] = true
		if kind.Line != "" {
			// What the author would tell them is what the section stands on.
			rules.facts["a-"+kind.Key] = true
			path.Pane.Facts = append(path.Pane.Facts, "a-"+kind.Key)
		}
		if rules.hrefs[kind.Href] = kind.Href != ""; !rules.hrefs[kind.Href] {
			delete(rules.hrefs, kind.Href)
		}
		path.Pane.ID = "path-" + kind.Key
		if !slices.Contains(rules.blocks, path.Pane.Kind) || path.Pane.Block == nil || len(path.Pane.Block.Only) == 0 {
			path.Pane.Kind = "creative"
		}
		rules.planned(&path.Pane, look)
		// An hour or a price that is nowhere in the source was made up.
		for _, digits := range number.FindAllString(kind.Line, -1) {
			numbers[strings.TrimLeft(digits, "0")] = true
		}
		path.Pane.Points = slices.DeleteFunc(path.Pane.Points, func(point string) bool {
			return slices.ContainsFunc(number.FindAllString(point, -1), func(digits string) bool { return !numbers[strings.TrimLeft(digits, "0")] })
		})
		if path.Pane.Kind == "creative" && len(path.Pane.Points) == 0 {
			return "a section said nothing, or gave numbers, dates or hours that the pages do not."
		}
		if strings.TrimSpace(path.Pane.Heading) == "" {
			return "a section had no heading."
		}
		ordered = append(ordered, path)
	}
	written.Paths = ordered
	return ""
}

// numbersIn are the numbers the source gives, without the zeros before them.
func numbersIn(pages []sitereader.Page) map[string]bool {
	numbers := map[string]bool{"": true}
	for _, page := range pages {
		for _, digits := range number.FindAllString(page.Text, -1) {
			numbers[strings.TrimLeft(digits, "0")] = true
		}
	}
	return numbers
}
