package repositories

import "time"

// Redirect sends a visitor from an old page slug to a live page's slug.
type Redirect struct {
	FromSlug  string    `json:"fromSlug"`
	ToSlug    string    `json:"toSlug"`
	CreatedAt time.Time `json:"createdAt"`
}

// RedirectRepository stores the redirects for moved pages.
type RedirectRepository interface {
	FindAll(tenantID string) ([]*Redirect, error)
	FindByFrom(tenantID, fromSlug string) (*Redirect, error)
	// Save points fromSlug at toSlug in one transaction: it drops any redirect from
	// toSlug (no loop), points every redirect aimed at fromSlug at toSlug (no chain),
	// and adds fromSlug's redirect or points it at the new target.
	Save(tenantID, fromSlug, toSlug string) error
	Delete(tenantID, fromSlug string) (bool, error)
}
