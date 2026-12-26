package services

import (
	"errors"
	"fmt"
	"strings"

	"github.com/AtRiskMedia/tractstack-go/internal/domain/repositories"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/observability/logging"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
)

// Reasons a redirect is refused at save. Handlers answer each with a 400.
var (
	ErrRedirectSlug     = errors.New("a redirect slug may hold only lowercase letters, digits and hyphens")
	ErrRedirectSelf     = errors.New("a redirect cannot point at its own slug")
	ErrRedirectShadow   = errors.New("a live page already uses this slug, so the redirect would never be followed")
	ErrRedirectNoTarget = errors.New("the target must be the slug of a live page")
)

// RedirectService keeps the redirects for moved pages. Every redirect points at a live
// page and no old slug is a live page, so a redirect is always one hop: no chain, no loop.
type RedirectService struct {
	logger *logging.ChanneledLogger
}

// NewRedirectService creates a new redirect service singleton.
func NewRedirectService(logger *logging.ChanneledLogger) *RedirectService {
	return &RedirectService{logger: logger}
}

// pageExists reports whether a live page uses a slug.
type pageExists func(slug string) (bool, error)

func livePages(tenantCtx *tenant.Context) pageExists {
	return func(slug string) (bool, error) {
		node, err := tenantCtx.StoryFragmentRepo().FindBySlug(tenantCtx.TenantID, slug)
		if err != nil {
			return false, err
		}
		return node != nil, nil
	}
}

// normaliseRedirectSlug drops surrounding spaces and slashes, so "/old-page/" is "old-page".
func normaliseRedirectSlug(slug string) (string, error) {
	slug = strings.Trim(strings.TrimSpace(slug), "/")
	if !slugRegex.MatchString(slug) {
		return "", ErrRedirectSlug
	}
	return slug, nil
}

// List returns every redirect.
func (s *RedirectService) List(tenantCtx *tenant.Context) ([]*repositories.Redirect, error) {
	return tenantCtx.RedirectRepo().FindAll(tenantCtx.TenantID)
}

// Resolve returns the slug an old slug moved to, or "" when it has no redirect or it leads
// to a draft, which is not told.
func (s *RedirectService) Resolve(tenantCtx *tenant.Context, fromSlug string) (string, error) {
	to, err := resolveRedirect(tenantCtx.RedirectRepo(), tenantCtx.TenantID, fromSlug)
	if err != nil || to == "" {
		return "", err
	}
	page, err := tenantCtx.StoryFragmentRepo().FindBySlug(tenantCtx.TenantID, to)
	if err != nil || page == nil || !page.IsPublished {
		return "", err
	}
	return to, nil
}

func resolveRedirect(repo repositories.RedirectRepository, tenantID, fromSlug string) (string, error) {
	from, err := normaliseRedirectSlug(fromSlug)
	if err != nil {
		return "", nil
	}
	rd, err := repo.FindByFrom(tenantID, from)
	if err != nil || rd == nil {
		return "", err
	}
	// Only a page slug is ever a target, so a redirect cannot leave the site.
	if !slugRegex.MatchString(rd.ToSlug) {
		return "", nil
	}
	return rd.ToSlug, nil
}

// Add saves a redirect typed by an editor, after the guards in addRedirect.
func (s *RedirectService) Add(tenantCtx *tenant.Context, fromSlug, toSlug string) (*repositories.Redirect, error) {
	return addRedirect(tenantCtx.RedirectRepo(), tenantCtx.TenantID, livePages(tenantCtx), fromSlug, toSlug)
}

// Delete removes the redirect for an old slug and reports whether there was one.
func (s *RedirectService) Delete(tenantCtx *tenant.Context, fromSlug string) (bool, error) {
	return tenantCtx.RedirectRepo().Delete(tenantCtx.TenantID, strings.Trim(strings.TrimSpace(fromSlug), "/"))
}

func addRedirect(repo repositories.RedirectRepository, tenantID string, isLive pageExists, fromSlug, toSlug string) (*repositories.Redirect, error) {
	from, err := normaliseRedirectSlug(fromSlug)
	if err != nil {
		return nil, err
	}
	to, err := normaliseRedirectSlug(toSlug)
	if err != nil {
		return nil, err
	}
	if from == to {
		return nil, ErrRedirectSelf
	}
	live, err := isLive(from)
	if err != nil {
		return nil, fmt.Errorf("failed to check page %s: %w", from, err)
	}
	if live {
		return nil, ErrRedirectShadow
	}
	live, err = isLive(to)
	if err != nil {
		return nil, fmt.Errorf("failed to check page %s: %w", to, err)
	}
	if !live {
		return nil, ErrRedirectNoTarget
	}
	// A redirect aimed at the old slug (its page since deleted) now goes straight on.
	if err := repo.Save(tenantID, from, to); err != nil {
		return nil, err
	}
	return repo.FindByFrom(tenantID, from)
}

// pageMoved points old at new, points every redirect aimed at old at new (no chain),
// and drops any redirect from new, which is a live page again (no loop, no shadow).
// A slug outside the page-slug rule gets no redirect, so none can leave the site.
func pageMoved(repo repositories.RedirectRepository, tenantID, oldSlug, newSlug string) error {
	if oldSlug == "" || newSlug == "" || oldSlug == newSlug {
		return nil
	}
	if !slugRegex.MatchString(oldSlug) || !slugRegex.MatchString(newSlug) {
		return ErrRedirectSlug
	}
	return repo.Save(tenantID, oldSlug, newSlug)
}
