package press

import (
	"encoding/json"
	"errors"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/application/services"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
	"github.com/AtRiskMedia/tractstack-go/pkg/config"
)

// What the sandbox allows. The day ends at midnight in the site's own time zone.
const (
	sandboxBuilds     = 50
	sandboxByVisitor  = 2
	sandboxByAddress  = 3
	sandboxChanges    = 10
	sandboxWhoChanges = 2
)

// LimitError is a limit that was reached: one of the sandbox (day, visitor, address,
// changes or who), or points on a hosted site. The browser has the words. Resets is when
// it starts again, and zero when it does not.
type LimitError struct {
	Which  string
	Resets time.Time
	// Left is how many points a hosted site has, and Need how many a draft needs to begin.
	Left int
	Need int
}

func (e *LimitError) Error() string { return "limit: " + e.Which }

// day is the first moment of today on the site, and of tomorrow.
func (s *Service) day(t *tenant.Context) (from, to time.Time) {
	zone := time.Local
	if brand := t.CurrentConfig().BrandConfig; brand != nil && brand.Scheduling.Timezone != "" {
		if loaded, err := time.LoadLocation(brand.Scheduling.Timezone); err == nil {
			zone = loaded
		}
	}
	now := s.now().In(zone)
	from = time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, zone)
	return from.UTC(), time.Date(now.Year(), now.Month(), now.Day()+1, 0, 0, 0, 0, zone).UTC()
}

// mayBegin counts the builds kept, so a restart forgets nothing.
func (s *Service) mayBegin(t *tenant.Context, owner Owner) error {
	if !owner.Sandbox {
		return nil
	}
	from, to := s.day(t)
	var all, visitor, address int
	err := t.Database.Conn.QueryRow(`SELECT COUNT(*), COALESCE(SUM(owner = ?), 0), COALESCE(SUM(address = ? AND address <> ''), 0) FROM page_builds WHERE owner LIKE 'sandbox:%' AND source NOT LIKE '{"kind":"suitcase"%' AND created_at >= ?`, owner.ID, owner.Address, from).
		Scan(&all, &visitor, &address)
	switch {
	case err != nil:
		return err
	case visitor >= sandboxByVisitor:
		return &LimitError{Which: "visitor", Resets: to}
	case address >= sandboxByAddress:
		return &LimitError{Which: "address", Resets: to}
	case all >= sandboxBuilds:
		return &LimitError{Which: "day", Resets: to}
	}
	return nil
}

// spend counts something a sandbox build may do only so often.
func (s *Service) spend(t *tenant.Context, b *build, what string, most int) error {
	name := "count:" + what
	b.mu.Lock()
	count := 0
	if kept := b.steps[name]; kept != nil {
		_ = json.Unmarshal(kept.Result, &count)
	}
	b.mu.Unlock()
	if count >= most {
		return &LimitError{Which: what}
	}
	raw, _ := json.Marshal(count + 1)
	return s.put(t, b, name, step{State: done, Result: raw})
}

// Change drafts a section again as a sandbox visitor asks. An account on its own site
// uses the editor's own tools for it.
func (s *Service) Change(t *tenant.Context, owner Owner, id string, asked DraftRequest) (*services.LLMResult, error) {
	b, err := s.find(t, owner, id)
	if err != nil {
		return nil, err
	}
	if len(asked.System)+len(asked.User) > maxSectionText || strings.TrimSpace(asked.User) == "" {
		return nil, ErrTooMuch
	}
	if owner.Sandbox {
		if err := s.spend(t, b, "changes", sandboxChanges); err != nil {
			return nil, err
		}
	}
	result, cost, err := s.write(t, services.LLMCall{System: asked.System, User: asked.User, Effort: "medium", MaxTokens: 16_000, Timeout: 2 * time.Minute})
	_ = s.put(t, b, "changes", step{State: done, Cost: cost})
	if err == nil && owner.Sandbox {
		s.Count(t, "changed")
	}
	return result, err
}

// The steps counted for each day of the sandbox. Nothing about who took them is kept.
var sandboxSteps = []string{
	"arrived", "go", "unread:address", "unread:unreachable", "unread:refused", "unread:empty", "unread:other",
	"dealt", "build", "ready", "candidate", "who:yes", "who:no", "pressed", "changed", "keep", "downloaded", "hand", "hosting", "limit",
}

// counted by the browser's word; the others are counted where they happen.
var saidByBrowser = []string{"arrived", "pressed", "keep", "downloaded", "hand", "hosting"}

// ErrStep is a step the sandbox does not count.
var ErrStep = errors.New("no such step")

// Said counts a step the visitor's browser tells of.
func (s *Service) Said(t *tenant.Context, name string) error {
	if !slices.Contains(saidByBrowser, name) {
		return ErrStep
	}
	s.Count(t, name)
	return nil
}

// Count adds one to a step of the sandbox's day.
func (s *Service) Count(t *tenant.Context, name string) { s.count(t, name, 1) }

func (s *Service) count(t *tenant.Context, name string, by int64) {
	from, _ := s.day(t)
	if _, err := t.Database.Conn.Exec(`INSERT INTO sandbox_days (day, step, number) VALUES (?, ?, ?) ON CONFLICT(day, step) DO UPDATE SET number = number + excluded.number`, from.Format(time.DateOnly), name, by); err != nil {
		s.logger.System().Error("Could not count a step of the sandbox", "tenantId", t.TenantID, "step", name, "error", err)
	}
}

// SandboxDay is one day's counts.
type SandboxDay struct {
	Day   string           `json:"day"`
	Steps map[string]int64 `json:"steps"`
}

// Days gives the counts of the last days, newest first, and whether the sandbox is on.
func (s *Service) Days(t *tenant.Context, days int) (list []SandboxDay, on bool, err error) {
	list = []SandboxDay{}
	from, _ := s.day(t)
	rows, err := t.Database.Conn.Query(`SELECT day, step, number FROM sandbox_days WHERE day > ? ORDER BY day DESC, step`, from.AddDate(0, 0, -days).Format(time.DateOnly))
	if err != nil {
		return nil, false, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var day, name string
		var number int64
		if err := rows.Scan(&day, &name, &number); err != nil {
			return nil, false, err
		}
		day = day[:min(len(day), len(time.DateOnly))]
		if len(list) == 0 || list[len(list)-1].Day != day {
			list = append(list, SandboxDay{Day: day, Steps: map[string]int64{}})
		}
		list[len(list)-1].Steps[name] = number
	}
	return list, SandboxOn(), rows.Err()
}

// SandboxOn says this install has a sandbox.
func SandboxOn() bool { return config.SandboxSecret != "" && !config.EnableMultiTenant }

// gone takes a sandbox visitor's build away but keeps the row, which is what the day's
// limits count.
func (s *Service) gone(t *tenant.Context, id string) error {
	s.mu.Lock()
	delete(s.live, t.TenantID+"/"+id)
	s.mu.Unlock()
	if _, err := t.Database.Conn.Exec(`DELETE FROM page_build_steps WHERE build_id = ?`, id); err != nil {
		return err
	}
	if _, err := t.Database.Conn.Exec(`UPDATE page_builds SET status = 'gone', source = '{}', site = '{}' WHERE id = ?`, id); err != nil {
		return err
	}
	return os.RemoveAll(folder(t.TenantID, id))
}

// tell counts how a sandbox build came out, once.
func (s *Service) tell(t *tenant.Context, b *build, outcome string) {
	if !strings.HasPrefix(b.owner, "sandbox:") || b.get("told:"+outcome).State == done {
		return
	}
	_ = s.put(t, b, "told:"+outcome, step{State: done})
	switch outcome {
	case ready:
		s.Count(t, "ready")
	case dealt:
		s.Count(t, "dealt")
		if len(b.check().Offered) >= 2 {
			s.Count(t, "candidate")
		}
	case failed:
		code := b.get("read").Error
		if problem, ok := strings.CutPrefix(code, "read:"); ok {
			name := "unread:" + problem
			if !slices.Contains(sandboxSteps, name) {
				name = "unread:other"
			}
			s.Count(t, name)
		}
	}
}

// billed adds what a sandbox build's calls cost to the day.
func (s *Service) billed(t *tenant.Context, b *build, cost int64) {
	if cost > 0 && strings.HasPrefix(b.owner, "sandbox:") {
		s.count(t, "cost", cost)
	}
}
