package press

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/application/services"
	"github.com/AtRiskMedia/tractstack-go/internal/domain/entities/content"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/observability/logging"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/security"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/utilities"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/webfetch"
	"github.com/AtRiskMedia/tractstack-go/pkg/config"
)

// What a request about a build can be refused for.
var (
	ErrNoBuild     = errors.New("there is no such draft")
	ErrBuilding    = errors.New("a draft is being made already")
	ErrSource      = errors.New("give an address, a channel, some words or your answers")
	ErrPane        = errors.New("that section is not part of this draft")
	ErrTooMuch     = errors.New("that is more than a section can hold")
	ErrUnfinished  = errors.New("the draft is not finished yet")
	ErrVisitors    = errors.New("those are not the paths of this draft, or there are four already")
	ErrPicture     = errors.New("there is no such picture")
	errNotAChannel = errors.New("no-channel")
)

// The states of a build and of a step.
const (
	running = "running"
	// dealt is a build whose cards wait for their author.
	dealt  = "dealt"
	ready  = "ready"
	failed = "failed"
	done   = "done"
	// saved is a build whose pages were saved to the site.
	saved = "saved"
)

const (
	// keepBuilds and keepSandboxBuilds are how long a build is kept.
	keepBuilds        = 30 * 24 * time.Hour
	keepSandboxBuilds = 7 * 24 * time.Hour

	maxSectionText = 200_000
	draftsAtOnce   = 6
	draftsSlowed   = 2
)

// Owner is whose a build is: an account, or a visitor of the sandbox.
type Owner struct {
	ID      string
	Sandbox bool
	// Address is a hash of the network address a sandbox visitor came from.
	Address string
}

// OnSite is what the site was when the build began. It is kept with the build, so the
// same build always asks the same things.
type OnSite struct {
	// InUse says the site has a published page: its fonts and colours are kept.
	InUse   bool    `json:"inUse"`
	Fonts   string  `json:"fonts,omitempty"`
	Colours string  `json:"colours,omitempty"`
	Asks    []Asked `json:"asks,omitempty"`
	// Blocks are the ready-made blocks the site offers.
	Blocks []string `json:"blocks,omitempty"`
}

type step struct {
	Fingerprint string
	State       string
	Error       string
	Result      json.RawMessage
	// Cost is in millionths of a US dollar.
	Cost int64
	// version is the build's when this step last changed.
	version int64
}

type build struct {
	mu      sync.Mutex
	id      string
	owner   string
	status  string
	source  Source
	site    OnSite
	created time.Time
	steps   map[string]*step
	version int64

	// What is only worth knowing while the build runs.
	advancing bool
	pending   bool
	again     map[string]bool
	reading   []string
	found     []string
	partial   *Plan
}

// gate holds back a tenant's drafting calls: six at once, two after its account was told
// to slow down.
type gate struct {
	mu     sync.Mutex
	free   *sync.Cond
	busy   int
	slowed time.Time
}

// Service makes first drafts.
type Service struct {
	logger  *logging.ChanneledLogger
	llm     *services.LLMService
	youtube *services.YouTubeService
	epinets *services.EpinetService

	mu    sync.Mutex
	live  map[string]*build
	gates map[string]*gate

	// Tests set these.
	fetcher     func(timeout time.Duration) *webfetch.Client
	channelBase string
	now         func() time.Time
	pause       time.Duration
}

// NewService makes the service. Start clears old builds.
func NewService(llm *services.LLMService, youtube *services.YouTubeService, epinets *services.EpinetService, logger *logging.ChanneledLogger) *Service {
	return &Service{
		logger: logger, llm: llm, youtube: youtube, epinets: epinets,
		live: map[string]*build{}, gates: map[string]*gate{},
		fetcher: func(timeout time.Duration) *webfetch.Client { return webfetch.New(timeout) },
		now:     func() time.Time { return time.Now().UTC() },
		pause:   15 * time.Second,
	}
}

func fingerprint(inputs ...any) string {
	raw, _ := json.Marshal(inputs)
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:12])
}

func folder(tenantID, id string) string {
	return filepath.Join(config.BackendPath, "config", tenantID, "builds", id)
}

// Begin starts a build for an owner who has none under way.
func (s *Service) Begin(t *tenant.Context, owner Owner, source Source, blocks []string) (string, error) {
	source.Address, source.Words = strings.TrimSpace(source.Address), strings.TrimSpace(source.Words)
	switch source.Kind {
	case "website", "youtube":
		if source.Address == "" || len(source.Address) > 500 {
			return "", ErrSource
		}
	case "words":
		if len(strings.Fields(source.Words)) < 20 || len(source.Words) > 100_000 {
			return "", ErrSource
		}
	case "answers":
		if len(source.Answers) != 3 || strings.TrimSpace(source.Answers[0]) == "" || len(strings.Join(source.Answers, "")) > 10_000 || len(source.Videos) > 6 {
			return "", ErrSource
		}
	default:
		return "", ErrSource
	}
	if !slices.Contains([]string{"", "hire", "join", "follow", "buy", "support"}, source.Type) {
		return "", ErrSource
	}
	if _, ok := tenant.TextVendor(t.CurrentConfig()); !ok {
		return "", &services.LLMError{Kind: services.LLMOff}
	}
	if err := s.enoughPoints(t, owner); err != nil {
		return "", err
	}
	site, err := s.onSite(t, owner, blocks)
	if err != nil {
		return "", err
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	var under int
	if err := t.Database.Conn.QueryRow(`SELECT COUNT(*) FROM page_builds WHERE owner = ? AND status IN (?, ?, ?, ?)`, owner.ID, running, dealt, ready, failed).Scan(&under); err != nil {
		return "", err
	}
	if under > 0 {
		return "", ErrBuilding
	}
	if err := s.mayBegin(t, owner); err != nil {
		var limit *LimitError
		if errors.As(err, &limit) {
			s.Count(t, "limit")
		}
		return "", err
	}
	b := &build{id: security.GenerateULID(), owner: owner.ID, status: running, source: source, site: site, created: s.now(), steps: map[string]*step{}, again: map[string]bool{}}
	if err := s.insert(t, b, owner.Address); err != nil {
		return "", err
	}
	s.live[t.TenantID+"/"+b.id] = b
	if owner.Sandbox {
		s.Count(t, "go")
	}
	s.advance(t, b)
	return b.id, nil
}

func (s *Service) insert(t *tenant.Context, b *build, address string) error {
	source, _ := json.Marshal(b.source)
	site, _ := json.Marshal(b.site)
	_, err := t.Database.Conn.Exec(`INSERT INTO page_builds (id, owner, address, status, source, site, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		b.id, b.owner, address, b.status, string(source), string(site), b.created, b.created)
	return err
}

// onSite looks at the site the draft is for. The sandbox's own site is not the one its
// visitors are drafting, so nothing of it is told.
func (s *Service) onSite(t *tenant.Context, owner Owner, blocks []string) (OnSite, error) {
	site := OnSite{}
	for _, block := range blocks {
		if (block == "mailing-list" || block == "contact-form") && !slices.Contains(site.Blocks, block) {
			site.Blocks = append(site.Blocks, block)
		}
	}
	if owner.Sandbox {
		return site, nil
	}
	pages, err := t.StoryFragmentRepo().FindAll(t.TenantID)
	if err != nil {
		return site, err
	}
	site.InUse = slices.ContainsFunc(pages, func(page *content.StoryFragmentNode) bool {
		return page != nil && page.IsPublished && len(page.PaneIDs) > 0
	})
	if brand := t.CurrentConfig().BrandConfig; brand != nil && site.InUse {
		site.Colours = brand.BrandColours
		if brand.BrandFonts != nil {
			site.Fonts = brand.BrandFonts.HeadingName + " + " + brand.BrandFonts.TextName
		}
	}
	beliefs, err := t.BeliefRepo().FindAll(t.TenantID)
	if err != nil {
		return site, err
	}
	for _, belief := range beliefs {
		if belief != nil && belief.Scale == "custom" && len(belief.CustomValues) > 1 {
			site.Asks = append(site.Asks, Asked{Question: belief.Title, Answers: belief.CustomValues})
		}
	}
	return site, nil
}

// find returns an owner's build, from memory or the database. One that was cut short by
// a restart goes on.
func (s *Service) find(t *tenant.Context, owner Owner, id string) (*build, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if b := s.live[t.TenantID+"/"+id]; b != nil {
		if b.owner != owner.ID {
			return nil, ErrNoBuild
		}
		return b, nil
	}
	b := &build{id: id, owner: owner.ID, steps: map[string]*step{}, again: map[string]bool{}, version: 1}
	var source, site string
	err := t.Database.Conn.QueryRow(`SELECT status, source, site, created_at FROM page_builds WHERE id = ? AND owner = ? AND status <> 'gone'`, id, owner.ID).Scan(&b.status, &source, &site, &b.created)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNoBuild
	}
	if err != nil {
		return nil, err
	}
	if err := errors.Join(json.Unmarshal([]byte(source), &b.source), json.Unmarshal([]byte(site), &b.site)); err != nil {
		return nil, err
	}
	rows, err := t.Database.Conn.Query(`SELECT name, fingerprint, state, result, error, cost FROM page_build_steps WHERE build_id = ?`, id)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var name, result string
		kept := &step{version: 1}
		if err := rows.Scan(&name, &kept.Fingerprint, &kept.State, &result, &kept.Error, &kept.Cost); err != nil {
			return nil, err
		}
		kept.Result = json.RawMessage(result)
		b.steps[name] = kept
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	s.live[t.TenantID+"/"+id] = b
	if b.status == running {
		s.advance(t, b)
	}
	for name, kept := range b.steps {
		if key, isDraft := strings.CutPrefix(name, "draft:"); isDraft && kept.State == running {
			var asked DraftRequest
			if json.Unmarshal(kept.Result, &asked) == nil {
				s.draft(t, b, key, asked, kept.Fingerprint)
			}
		}
	}
	return b, nil
}

// Current is the id of an owner's build that is not saved yet, or "".
func (s *Service) Current(t *tenant.Context, owner Owner) (string, error) {
	var id string
	err := t.Database.Conn.QueryRow(`SELECT id FROM page_builds WHERE owner = ? AND status <> ? AND status <> 'gone' ORDER BY created_at DESC LIMIT 1`, owner.ID, saved).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return id, err
}

// LastSaved is the id of the build an owner saved last, or "". A site that was not set up
// after it goes on from there.
func (s *Service) LastSaved(t *tenant.Context, owner Owner) (string, error) {
	var id string
	err := t.Database.Conn.QueryRow(`SELECT id FROM page_builds WHERE owner = ? AND status = ? ORDER BY created_at DESC LIMIT 1`, owner.ID, saved).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return id, err
}

// put keeps a step, in memory and in the database.
func (s *Service) put(t *tenant.Context, b *build, name string, next step) error {
	b.mu.Lock()
	b.version++
	next.version = b.version
	spent := next.Cost
	if before := b.steps[name]; before != nil {
		// What a step has cost is kept when it is made again.
		next.Cost += before.Cost
	}
	b.steps[name] = &next
	b.mu.Unlock()
	s.billed(t, b, spent)
	_, err := t.Database.Conn.Exec(`INSERT INTO page_build_steps (build_id, name, fingerprint, state, result, error, cost, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(build_id, name) DO UPDATE SET fingerprint = excluded.fingerprint, state = excluded.state, result = excluded.result, error = excluded.error, cost = excluded.cost, updated_at = excluded.updated_at`,
		b.id, name, next.Fingerprint, next.State, string(next.Result), next.Error, next.Cost, s.now())
	if err != nil {
		s.logger.System().Error("Could not keep a step of a draft", "tenantId", t.TenantID, "build", b.id, "step", name, "error", err)
	}
	return err
}

func (s *Service) setStatus(t *tenant.Context, b *build, status string) {
	b.mu.Lock()
	b.status = status
	b.version++
	b.mu.Unlock()
	if _, err := t.Database.Conn.Exec(`UPDATE page_builds SET status = ?, updated_at = ? WHERE id = ?`, status, s.now(), b.id); err != nil {
		s.logger.System().Error("Could not keep the state of a draft", "tenantId", t.TenantID, "build", b.id, "error", err)
	}
}

func (b *build) get(name string) step {
	b.mu.Lock()
	defer b.mu.Unlock()
	if kept := b.steps[name]; kept != nil {
		return *kept
	}
	return step{}
}

// result reads a finished step into v.
func (b *build) result(name string, v any) bool {
	kept := b.get(name)
	return kept.State == done && len(kept.Result) > 0 && json.Unmarshal(kept.Result, v) == nil
}

func (b *build) touch() {
	b.mu.Lock()
	b.version++
	b.mu.Unlock()
}

// errorCode is how a failure is named to the browser, which has the words for it.
func errorCode(err error) string {
	if llmErr, ok := services.AsLLMError(err); ok {
		return "llm:" + string(llmErr.Kind) + ":" + string(llmErr.Vendor)
	}
	return readCode(err)
}

// lasting reports whether a failure would be the same if it were tried again. One of no
// vendor is a reply our own rules sent back, twice already.
func lasting(err error) bool {
	llmErr, ok := services.AsLLMError(err)
	return !ok || llmErr.Vendor == "" || llmErr.Kind == services.LLMKey || llmErr.Kind == services.LLMCredit || llmErr.Kind == services.LLMOff
}

// do runs a step, or gives what it gave before. The same inputs are never asked twice.
// With other inputs a finished step is made again only when redo says so.
func (s *Service) do(t *tenant.Context, b *build, name string, redo bool, inputs any, make func() (any, int64, error)) error {
	print := fingerprint(inputs)
	if kept := b.get(name); kept.State == done && (kept.Fingerprint == print || !redo) {
		return nil
	}
	_ = s.put(t, b, name, step{Fingerprint: print, State: running})
	made, cost, err := make()
	if err != nil && !lasting(err) {
		s.logger.System().Warn("A step of a draft is tried again", "tenantId", t.TenantID, "build", b.id, "step", name, "error", err)
		var more int64
		made, more, err = make()
		cost += more
	}
	if err != nil {
		s.logger.System().Error("A step of a draft failed", "tenantId", t.TenantID, "build", b.id, "step", name, "error", err)
		_ = s.put(t, b, name, step{Fingerprint: print, State: failed, Error: errorCode(err), Cost: cost})
		return err
	}
	raw, err := json.Marshal(made)
	if err != nil {
		return err
	}
	return s.put(t, b, name, step{Fingerprint: print, State: done, Result: raw, Cost: cost})
}

// advance takes a build as far as it goes by itself. Called while it runs, it goes round
// once more.
func (s *Service) advance(t *tenant.Context, b *build) {
	b.mu.Lock()
	b.pending = true
	if b.advancing {
		b.mu.Unlock()
		return
	}
	b.advancing = true
	b.mu.Unlock()
	utilities.Go("first draft "+b.id, s.logger.System(), func() {
		defer utilities.Recover("first draft "+b.id, s.logger.System(), func(any) {
			b.mu.Lock()
			b.advancing = false
			b.mu.Unlock()
			s.setStatus(t, b, failed)
		})
		for {
			b.mu.Lock()
			if !b.pending {
				b.advancing = false
				b.mu.Unlock()
				return
			}
			b.pending = false
			b.mu.Unlock()
			err := s.run(t, b)
			b.mu.Lock()
			more := b.pending
			b.mu.Unlock()
			switch {
			case more:
			case err != nil:
				s.tell(t, b, failed)
				s.setStatus(t, b, failed)
			case !b.asked():
				s.tell(t, b, dealt)
				s.setStatus(t, b, dealt)
			default:
				s.tell(t, b, ready)
				s.setStatus(t, b, ready)
			}
		}
	})
}

// Remove deletes a build: its rows and its folder.
func (s *Service) Remove(t *tenant.Context, owner Owner, id string) error {
	if _, err := s.find(t, owner, id); err != nil {
		return err
	}
	if owner.Sandbox {
		return s.gone(t, id)
	}
	return s.remove(t, id)
}

func (s *Service) remove(t *tenant.Context, id string) error {
	s.mu.Lock()
	delete(s.live, t.TenantID+"/"+id)
	s.mu.Unlock()
	if _, err := t.Database.Conn.Exec(`DELETE FROM page_build_steps WHERE build_id = ?`, id); err != nil {
		return err
	}
	if _, err := t.Database.Conn.Exec(`DELETE FROM page_builds WHERE id = ?`, id); err != nil {
		return err
	}
	return os.RemoveAll(folder(t.TenantID, id))
}

// Saved notes that a build's pages are on the site. belief is the question they ask, if
// they ask one: it goes to the front of the site's journey when nothing there asks yet.
func (s *Service) Saved(t *tenant.Context, owner Owner, id, belief string) error {
	b, err := s.find(t, owner, id)
	if err != nil {
		return err
	}
	if belief != "" && !owner.Sandbox {
		node, err := t.BeliefRepo().FindBySlug(t.TenantID, belief)
		if err != nil {
			return err
		}
		if node != nil {
			if err := s.epinets.AskFirst(t, node); err != nil {
				return err
			}
		}
	}
	s.setStatus(t, b, saved)
	return nil
}

// Start clears builds that are old enough, once an hour, until ctx is done.
func (s *Service) Start(ctx context.Context, manager *tenant.Manager) {
	clock := time.NewTicker(time.Hour)
	defer clock.Stop()
	for {
		for tenantID, info := range manager.GetDetector().GetRegistry().Tenants {
			if info.Status != "active" || ctx.Err() != nil {
				continue
			}
			if t, err := manager.NewContextFromID(tenantID); err == nil {
				s.clear(t)
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-clock.C:
		}
	}
}

func (s *Service) clear(t *tenant.Context) {
	defer utilities.Recover("clear old drafts", s.logger.System(), nil)
	rows, err := t.Database.Conn.Query(`SELECT id FROM page_builds WHERE created_at < ? OR (owner LIKE 'sandbox:%' AND created_at < ?)`, s.now().Add(-keepBuilds), s.now().Add(-keepSandboxBuilds))
	if err != nil {
		s.logger.System().Error("Could not look for old drafts", "tenantId", t.TenantID, "error", err)
		return
	}
	var old []string
	for rows.Next() {
		var id string
		if rows.Scan(&id) == nil {
			old = append(old, id)
		}
	}
	_ = rows.Close()
	for _, id := range old {
		if err := s.remove(t, id); err != nil {
			s.logger.System().Error("Could not delete an old draft", "tenantId", t.TenantID, "build", id, "error", err)
		}
	}
}

// Retry goes on after a failure. again names a step to make anew: plan, for a card that
// was changed after the pages were planned.
func (s *Service) Retry(t *tenant.Context, owner Owner, id, again string) error {
	b, err := s.find(t, owner, id)
	if err != nil {
		return err
	}
	if again != "" && again != "plan" {
		return fmt.Errorf("%w: %s", ErrPane, again)
	}
	if again != "" {
		b.mu.Lock()
		b.again[again] = true
		b.mu.Unlock()
	}
	s.setStatus(t, b, running)
	s.advance(t, b)
	return nil
}
