package tenant

// A published Context and its Config are never written again. A change is made on a
// copy of the currently published config and, once persisted, published as a new
// Context: readers that hold the old one keep a consistent snapshot.

// cloneConfig copies a config and its brand config. Maps, slices and the pointers
// inside BrandConfig stay shared, so they must be replaced, never changed in place.
func cloneConfig(cfg *Config) *Config {
	next := *cfg
	if cfg.BrandConfig != nil {
		brand := *cfg.BrandConfig
		next.BrandConfig = &brand
	}
	return &next
}

// CurrentConfig returns the tenant's currently published config, which may be newer
// than this context's own snapshot. A context with no manager, or whose tenant has no
// cached context, returns its own Config. The result must be treated as read-only.
func (ctx *Context) CurrentConfig() *Config {
	if ctx.manager != nil {
		if published := ctx.manager.cachedContext(ctx.TenantID); published != nil {
			return published.Config
		}
	}
	return ctx.Config
}

// UpdateConfig changes the tenant's config: under the tenant mutex it copies the
// currently published config (not this context's snapshot, which may be stale), runs
// apply on the copy, runs persist on it, and only when both succeed publishes a new
// Context holding the copy. It returns the persisted config; on error nothing changes.
// When no context is cached, the config is loaded from disk, persisted and not
// published: the next get builds from disk. apply and persist must not make network
// calls or get a tenant context.
//
// A context with no manager (test literals, the inactive-tenant fallback) copies its own
// Config, runs apply and persist, and sets its own Config to the copy.
func (ctx *Context) UpdateConfig(apply func(*Config) error, persist func(*Config) error) (*Config, error) {
	if ctx.manager == nil {
		next := cloneConfig(ctx.Config)
		if err := apply(next); err != nil {
			return nil, err
		}
		if err := persist(next); err != nil {
			return nil, err
		}
		ctx.Config = next
		return next, nil
	}
	return ctx.manager.updateConfig(ctx.TenantID, apply, persist)
}

func (m *Manager) updateConfig(tenantID string, apply func(*Config) error, persist func(*Config) error) (*Config, error) {
	tenantMutex := m.tenantMutex(tenantID)
	tenantMutex.Lock()
	defer tenantMutex.Unlock()

	published := m.cachedContext(tenantID)
	var base *Config
	if published != nil {
		base = published.Config
	} else {
		loaded, err := LoadTenantConfig(tenantID, m.logger)
		if err != nil {
			return nil, err
		}
		base = loaded
	}

	next := cloneConfig(base)
	if err := apply(next); err != nil {
		return nil, err
	}
	if err := persist(next); err != nil {
		return nil, err
	}

	if published != nil {
		replacement := *published
		replacement.Config = next
		m.storeContext(&replacement)
	}
	return next, nil
}
