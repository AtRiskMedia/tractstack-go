package services

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/caching/types"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/observability/logging"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/persistence/database"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/security"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/utilities"
	"github.com/AtRiskMedia/tractstack-go/pkg/config"
)

// Reasons a campaign is refused at save. Handlers answer each with a 400.
var (
	ErrCampaignName  = errors.New("give the campaign a name of 80 characters or fewer")
	ErrCampaignCode  = errors.New("the link's ending may hold only lowercase letters, digits and single hyphens, 40 at most")
	ErrCampaignTaken = errors.New("another campaign already uses this link ending")
	ErrCampaignPage  = errors.New("the page this link goes to does not exist")
	ErrCampaignPath  = errors.New("choose a visitor question and one of its answers")
)

// maxReferrerCampaigns bounds the rows made from the Referer header, which anyone can
// send: past it, a site not seen before is not recorded.
const maxReferrerCampaigns = 200

const (
	maxCampaignName = 80
	maxCampaignCode = 40
)

var (
	campaignCodeRegex = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)
	referrerHostRegex = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]*[a-z0-9])?(\.[a-z0-9]([a-z0-9-]*[a-z0-9])?)*\.[a-z][a-z0-9-]*[a-z0-9]$`)
)

// Campaign is one link an author shares: where it goes and, if it opens a path, the
// question and answer it opens. Code is the link's ending (?from=code) and never changes,
// because the link is already out in the world.
type Campaign struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Code       string `json:"code"`
	PageSlug   string `json:"pageSlug"`
	BeliefSlug string `json:"beliefSlug"`
	Answer     string `json:"answer"`
	Archived   bool   `json:"archived"`
	CreatedAt  string `json:"createdAt"`
	// Visitors is how many people who came by the link did anything on the site.
	Visitors int `json:"visitors"`
}

// Arrival is what a first request says about where the visitor came from: a campaign
// link's code, and the host name (never the address) of the site that linked here.
type Arrival struct {
	Code         string `json:"code,omitempty"`
	ReferrerHost string `json:"referrerHost,omitempty"`
}

// arrivedBy is the campaign an arrival belongs to, with the path its link opens.
type arrivedBy struct {
	campaignID string
	beliefSlug string
	answer     string
}

// CampaignService keeps the campaigns: the links an author makes, and the sites that
// visitors came from.
type CampaignService struct {
	logger *logging.ChanneledLogger
}

// NewCampaignService creates a new campaign service singleton.
func NewCampaignService(logger *logging.ChanneledLogger) *CampaignService {
	return &CampaignService{logger: logger}
}

const campaignVisitorCount = `(SELECT COUNT(DISTINCT v.fingerprint_id) FROM visits v WHERE v.campaign_id = c.id
	AND EXISTS (SELECT 1 FROM actions a WHERE a.fingerprint_id = v.fingerprint_id))`

// List returns the campaigns an author made, newest first.
func (s *CampaignService) List(tenantCtx *tenant.Context) ([]Campaign, error) {
	ctx, cancel := database.QueryContext()
	defer cancel()

	rows, err := tenantCtx.Database.Conn.QueryContext(ctx, `
		SELECT c.id, c.name, l.code, l.page_slug, l.belief_slug, l.answer, l.archived, CAST(c.created_at AS TEXT), `+campaignVisitorCount+`
		FROM campaign_links l JOIN campaigns c ON c.id = l.campaign_id
		ORDER BY c.id DESC`)
	if err != nil {
		return nil, fmt.Errorf("failed to read campaigns: %w", err)
	}
	defer func() { _ = rows.Close() }()

	list := []Campaign{}
	for rows.Next() {
		var c Campaign
		if err := rows.Scan(&c.ID, &c.Name, &c.Code, &c.PageSlug, &c.BeliefSlug, &c.Answer, &c.Archived, &c.CreatedAt, &c.Visitors); err != nil {
			return nil, fmt.Errorf("failed to read campaigns: %w", err)
		}
		list = append(list, c)
	}
	return list, rows.Err()
}

// Create makes a campaign and its link.
func (s *CampaignService) Create(tenantCtx *tenant.Context, c Campaign) (*Campaign, error) {
	if err := s.check(tenantCtx, &c); err != nil {
		return nil, err
	}
	c.Code = strings.TrimSpace(c.Code)
	if len(c.Code) > maxCampaignCode || !campaignCodeRegex.MatchString(c.Code) {
		return nil, ErrCampaignCode
	}
	c.ID = security.GenerateULID()
	c.Archived, c.Visitors = false, 0
	now := time.Now().UTC()
	c.CreatedAt = sqlTime(now)

	ctx, cancel := database.QueryContext()
	defer cancel()
	tx, err := tenantCtx.Database.Conn.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to save the campaign: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	var taken bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM campaign_links WHERE code = ?)`, c.Code).Scan(&taken); err != nil {
		return nil, fmt.Errorf("failed to save the campaign: %w", err)
	}
	if taken {
		return nil, ErrCampaignTaken
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO campaigns (id, name, source, created_at) VALUES (?, ?, 'link', ?)`, c.ID, c.Name, c.CreatedAt); err != nil {
		return nil, fmt.Errorf("failed to save the campaign: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO campaign_links (code, campaign_id, page_slug, belief_slug, answer) VALUES (?, ?, ?, ?, ?)`,
		c.Code, c.ID, c.PageSlug, c.BeliefSlug, c.Answer); err != nil {
		if strings.Contains(err.Error(), "UNIQUE constraint failed") {
			return nil, ErrCampaignTaken
		}
		return nil, fmt.Errorf("failed to save the campaign: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("failed to save the campaign: %w", err)
	}
	return &c, nil
}

// Update changes everything about a campaign but its link's ending. It reports whether
// the campaign exists.
func (s *CampaignService) Update(tenantCtx *tenant.Context, id string, c Campaign) (bool, error) {
	if err := s.check(tenantCtx, &c); err != nil {
		return false, err
	}
	ctx, cancel := database.QueryContext()
	defer cancel()
	tx, err := tenantCtx.Database.Conn.BeginTx(ctx, nil)
	if err != nil {
		return false, fmt.Errorf("failed to save the campaign: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	res, err := tx.ExecContext(ctx, `UPDATE campaign_links SET page_slug = ?, belief_slug = ?, answer = ?, archived = ? WHERE campaign_id = ?`,
		c.PageSlug, c.BeliefSlug, c.Answer, c.Archived, id)
	if err != nil {
		return false, fmt.Errorf("failed to save the campaign: %w", err)
	}
	if n, err := res.RowsAffected(); err != nil || n == 0 {
		return false, err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE campaigns SET name = ? WHERE id = ?`, c.Name, id); err != nil {
		return false, fmt.Errorf("failed to save the campaign: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return false, fmt.Errorf("failed to save the campaign: %w", err)
	}
	// The journey chart shows the new name at once.
	tenantCtx.CacheManager.SetCampaignVisitors(tenantCtx.TenantID, nil)
	return true, nil
}

// check tidies a campaign and refuses one whose page or path does not exist.
func (s *CampaignService) check(tenantCtx *tenant.Context, c *Campaign) error {
	c.Name = strings.Join(strings.Fields(c.Name), " ")
	if c.Name == "" || len([]rune(c.Name)) > maxCampaignName {
		return ErrCampaignName
	}
	c.PageSlug = strings.Trim(strings.TrimSpace(c.PageSlug), "/")
	page, err := tenantCtx.StoryFragmentRepo().FindBySlug(tenantCtx.TenantID, c.PageSlug)
	if err != nil {
		return fmt.Errorf("failed to look up the page: %w", err)
	}
	if page == nil {
		return ErrCampaignPage
	}
	if c.BeliefSlug == "" && c.Answer == "" {
		return nil
	}
	if c.BeliefSlug == "" || c.Answer == "" {
		return ErrCampaignPath
	}
	belief, err := tenantCtx.BeliefRepo().FindBySlug(tenantCtx.TenantID, c.BeliefSlug)
	if err != nil {
		return fmt.Errorf("failed to look up the question: %w", err)
	}
	if belief == nil || belief.Scale != "custom" || !slices.Contains(belief.CustomValues, c.Answer) {
		return ErrCampaignPath
	}
	return nil
}

// campaignByCode finds the campaign of a link, nil when there is none.
func campaignByCode(tenantCtx *tenant.Context, code string) (*arrivedBy, error) {
	if len(code) > maxCampaignCode || !campaignCodeRegex.MatchString(code) {
		return nil, nil
	}
	ctx, cancel := database.QueryContext()
	defer cancel()
	var a arrivedBy
	err := tenantCtx.Database.Conn.QueryRowContext(ctx, `SELECT campaign_id, belief_slug, answer FROM campaign_links WHERE code = ?`, code).
		Scan(&a.campaignID, &a.beliefSlug, &a.answer)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("failed to look up the campaign: %w", err)
	}
	return &a, nil
}

// campaignByReferrer finds the campaign of a site that linked here, and makes it the
// first time that site is seen. Only the host name is kept.
func campaignByReferrer(tenantCtx *tenant.Context, host string) (*arrivedBy, error) {
	host = strings.TrimPrefix(strings.ToLower(host), "www.")
	if len(host) > 100 || !referrerHostRegex.MatchString(host) {
		return nil, nil
	}
	ctx, cancel := database.QueryContext()
	defer cancel()
	conn := tenantCtx.Database.Conn
	const find = `SELECT id FROM campaigns WHERE http_referrer = ? ORDER BY id LIMIT 1`
	var a arrivedBy
	err := conn.QueryRowContext(ctx, find, host).Scan(&a.campaignID)
	if err == sql.ErrNoRows {
		// One statement, so two visitors at once make one row.
		if _, err = conn.ExecContext(ctx, `
			INSERT INTO campaigns (id, name, source, http_referrer, created_at)
			SELECT ?, ?, 'referrer', ?, ?
			WHERE NOT EXISTS (SELECT 1 FROM campaigns WHERE http_referrer = ?)
			AND (SELECT COUNT(*) FROM campaigns WHERE http_referrer > '') < ?`,
			security.GenerateULID(), host, host, sqlTime(time.Now()), host, maxReferrerCampaigns); err == nil {
			err = conn.QueryRowContext(ctx, find, host).Scan(&a.campaignID)
		}
	}
	if err == sql.ErrNoRows {
		return nil, nil // the bound is reached
	}
	if err != nil {
		return nil, fmt.Errorf("failed to record the referring site: %w", err)
	}
	return &a, nil
}

// arrivedByLink is the campaign of the link an arrival came by, nil when it came by none. A
// failure is logged and answered as nil: knowing where someone came from never costs them
// the page.
func (s *SessionService) arrivedByLink(tenantCtx *tenant.Context, arrival *Arrival) *arrivedBy {
	if arrival == nil || arrival.Code == "" {
		return nil
	}
	by, err := campaignByCode(tenantCtx, arrival.Code)
	if err != nil {
		s.logger.Analytics().Warn("Arrival not recorded", "tenantId", tenantCtx.TenantID, "error", err)
	}
	return by
}

// WriteVisitor writes the rows of a session's visitor, once: the visitor, and the visit
// with where it came from. It is called before anything is stored that names them. A
// session already written, or not known, costs nothing.
func WriteVisitor(tenantCtx *tenant.Context, sessionID string) error {
	session, known := tenantCtx.CacheManager.GetSession(tenantCtx.TenantID, sessionID)
	if !known || session.Unwritten == nil {
		return nil
	}
	visit := *session.Unwritten
	if visit.CampaignID == "" && visit.ReferrerHost != "" {
		if by, err := campaignByReferrer(tenantCtx, visit.ReferrerHost); err != nil {
			tenantCtx.Logger.Analytics().Warn("Arrival not recorded", "tenantId", tenantCtx.TenantID, "error", err)
		} else if by != nil {
			visit.CampaignID = by.campaignID
		}
	}

	ctx, cancel := database.QueryContext()
	defer cancel()
	tx, err := tenantCtx.Database.Conn.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("failed to write the visitor: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	// Two first events at once both come here; the second adds nothing.
	if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO fingerprints (id, lead_id, created_at) VALUES (?, NULL, ?)`, session.FingerprintID, visit.ArrivedAt); err != nil {
		return fmt.Errorf("failed to write the visitor: %w", err)
	}
	var campaignID any
	if visit.CampaignID != "" {
		campaignID = visit.CampaignID
	}
	if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO visits (id, fingerprint_id, campaign_id, created_at) VALUES (?, ?, ?, ?)`, session.VisitID, session.FingerprintID, campaignID, visit.ArrivedAt); err != nil {
		return fmt.Errorf("failed to write the visit: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("failed to write the visitor: %w", err)
	}
	next := *session
	next.Unwritten = nil
	tenantCtx.CacheManager.SetSession(tenantCtx.TenantID, &next)
	return nil
}

// arriveAgain records that a visitor who already has a session came back by a campaign's
// link: a new visit, and the link's path opened. A reload of the same link adds nothing.
// Only a link counts here. The referring site does not, because someone sent back from a
// payment page has not arrived from it.
func (s *SessionService) arriveAgain(tenantCtx *tenant.Context, session *types.SessionData, arrival *Arrival) *types.SessionData {
	if arrival == nil || arrival.Code == "" {
		return session
	}
	by := s.arrivedByLink(tenantCtx, arrival)
	if by == nil {
		return session
	}
	if session.Unwritten != nil {
		if session.Unwritten.CampaignID == by.campaignID {
			return session
		}
		visit := *session.Unwritten
		visit.CampaignID = by.campaignID
		next := *session
		next.Unwritten = &visit
		tenantCtx.CacheManager.SetSession(tenantCtx.TenantID, &next)
		openPath(tenantCtx, session.FingerprintID, by.beliefSlug, by.answer)
		return &next
	}

	ctx, cancel := database.QueryContext()
	defer cancel()
	var current sql.NullString
	if err := tenantCtx.Database.Conn.QueryRowContext(ctx, `SELECT campaign_id FROM visits WHERE id = ?`, session.VisitID).Scan(&current); err != nil {
		s.logger.Analytics().Warn("Arrival not recorded", "tenantId", tenantCtx.TenantID, "error", err)
		return session
	}
	if current.String == by.campaignID {
		return session
	}
	visitID, err := s.createVisit(ctx, tenantCtx, session.FingerprintID, by)
	if err != nil {
		s.logger.Analytics().Warn("Arrival not recorded", "tenantId", tenantCtx.TenantID, "error", err)
		return session
	}
	openPath(tenantCtx, session.FingerprintID, by.beliefSlug, by.answer)

	next := *session
	next.VisitID = visitID
	tenantCtx.CacheManager.SetSession(tenantCtx.TenantID, &next)
	now := time.Now().UTC()
	tenantCtx.CacheManager.SetVisitState(tenantCtx.TenantID, &types.VisitState{
		VisitID: visitID, FingerprintID: session.FingerprintID, CampaignID: &by.campaignID,
		StartTime: now, CreatedAt: now, LastActivity: now,
	})
	return &next
}

// openPath shows a visitor the sections held for an answer. It is kept in memory only and
// never stored as their answer: following a link is not saying who you are. What they have
// said themselves stands.
func openPath(tenantCtx *tenant.Context, fingerprintID, beliefSlug, answer string) {
	if beliefSlug == "" || answer == "" {
		return
	}
	tenantCtx.CacheManager.UpdateFingerprintState(tenantCtx.TenantID, fingerprintID, func(next *types.FingerprintState) bool {
		if len(next.HeldBeliefs[beliefSlug]) > 0 {
			return false
		}
		next.HeldBeliefs[beliefSlug] = []string{answer}
		return true
	})
}

// reopenPath opens a visit's path again after a restart lost it from memory, unless the
// visitor has since answered that question themselves or gone back on it.
func reopenPath(ctx context.Context, tenantCtx *tenant.Context, fingerprintID, visitID string) error {
	var beliefSlug, answer string
	err := tenantCtx.Database.Conn.QueryRowContext(ctx, `
		SELECT l.belief_slug, l.answer
		FROM visits v JOIN campaign_links l ON l.campaign_id = v.campaign_id
		WHERE v.id = ? AND l.belief_slug > ''
		AND NOT EXISTS (
			SELECT 1 FROM heldbeliefs h JOIN beliefs b ON b.id = h.belief_id
			WHERE h.fingerprint_id = v.fingerprint_id AND b.slug = l.belief_slug)`, visitID).Scan(&beliefSlug, &answer)
	if err == sql.ErrNoRows {
		return nil
	}
	if err != nil {
		return err
	}
	openPath(tenantCtx, fingerprintID, beliefSlug, answer)
	return nil
}

// campaignVisitorsQuery reads who came by which campaign through idx_visits_campaign_id.
// A comparison is never true for NULL, so visits with no campaign are not scanned.
const campaignVisitorsQuery = `
	SELECT v.campaign_id, c.name, v.fingerprint_id
	FROM visits v JOIN campaigns c ON c.id = v.campaign_id
	WHERE v.campaign_id > '' AND v.created_at >= ?`

// campaignVisitors returns who came by each campaign within the hours the charts can show.
// Like the known visitors, it is read at most once per tenant per current-hour TTL.
func campaignVisitors(tenantCtx *tenant.Context, now time.Time) (*types.CampaignVisitors, error) {
	if cached := tenantCtx.CacheManager.GetCampaignVisitors(tenantCtx.TenantID); cached != nil {
		if age := now.Sub(cached.ReadAt); age >= 0 && age <= config.CurrentHourTTL {
			return cached, nil
		}
	}
	ctx, cancel := database.QueryContext()
	defer cancel()
	// A visit starts before its events: a day more covers a session that began before the range.
	since := now.Add(-time.Duration(utilities.MaxAnalyticsHour+24) * time.Hour)
	rows, err := tenantCtx.Database.Conn.QueryContext(ctx, campaignVisitorsQuery, sqlTime(since))
	if err != nil {
		return nil, fmt.Errorf("failed to read campaign visitors: %w", err)
	}
	defer func() { _ = rows.Close() }()

	result := &types.CampaignVisitors{ReadAt: now, Names: map[string]string{}, Visitors: map[string]map[string]struct{}{}}
	for rows.Next() {
		var campaignID, name, fingerprintID string
		if err := rows.Scan(&campaignID, &name, &fingerprintID); err != nil {
			return nil, fmt.Errorf("failed to read campaign visitors: %w", err)
		}
		if result.Visitors[campaignID] == nil {
			result.Names[campaignID] = name
			result.Visitors[campaignID] = map[string]struct{}{}
		}
		result.Visitors[campaignID][fingerprintID] = struct{}{}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("failed to read campaign visitors: %w", err)
	}
	tenantCtx.CacheManager.SetCampaignVisitors(tenantCtx.TenantID, result)
	return result, nil
}
