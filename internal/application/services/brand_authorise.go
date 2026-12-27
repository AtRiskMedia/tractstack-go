package services

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/caching/types"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
)

// BrandRole is the least role allowed to change a brand field.
type BrandRole int

const (
	brandRoleNone BrandRole = iota
	brandRoleEditor
	brandRoleAdmin
	brandRoleMain
)

// BrandUpdateError is a refused brand update: Forbidden means the caller's role may not
// change Field (403), otherwise the new value is invalid (400).
type BrandUpdateError struct {
	Field     string
	Forbidden bool
	Message   string
}

func (e *BrandUpdateError) Error() string { return e.Message }

// BrandLookups are the content checks some brand fields need.
type BrandLookups struct {
	StoryFragmentSlugExists func(slug string) (bool, error)
	TractStackSlugExists    func(slug string) (bool, error)
}

var brandThemes = map[string]bool{
	"light": true, "light-bw": true, "light-bold": true,
	"dark": true, "dark-bw": true, "dark-bold": true,
}

var brandWordmarkModes = map[string]bool{"default": true, "wordmark": true, "logo": true, "name": true}

// siteLangPattern is a language tag as SITE_LANG holds one: a 2 or 3 letter language,
// then an optional 4 letter script, then an optional region (2 letters or 3 digits),
// in the usual letter case: en, fr-CA, zh-Hant, es-419.
var siteLangPattern = regexp.MustCompile(`^[a-z]{2,3}(-[A-Z][a-z]{3})?(-([A-Z]{2}|[0-9]{3}))?$`)

// brandField is one row of the brand field table: its JSON name, the least role that
// may change it, whether the request changes it (compared with the stored value after
// normalising both), and the rule a changed value must meet.
type brandField struct {
	key      string
	role     BrandRole
	changed  func(current *types.BrandConfig, req *BrandConfigUpdateRequest) bool
	validate func(req *BrandConfigUpdateRequest, domains []string, lookups BrandLookups) error
}

// stringChanged follows the merge rule of updateBrandConfigFields: an empty value
// keeps the stored one; any other value is a change when, trimmed, it differs from the
// trimmed stored value.
func stringChanged(value, stored string) bool {
	return value != "" && strings.TrimSpace(value) != strings.TrimSpace(stored)
}

// textChanged is for a text that may be empty: only an omitted value keeps the stored one.
func textChanged(value *string, stored string) bool {
	return value != nil && strings.TrimSpace(*value) != strings.TrimSpace(stored)
}

func boolChanged(value *bool, stored bool) bool {
	return value != nil && *value != stored
}

// assetChanged follows processBase64Assets: an upload replaces the asset, "" removes a
// stored one, and any other value must equal the stored one (plan 12's rule).
func assetChanged(value *string, upload, stored string) bool {
	if upload != "" {
		return true
	}
	return value != nil && *value != stored
}

func jsonChanged(value, stored any) bool {
	a, errA := json.Marshal(value)
	b, errB := json.Marshal(stored)
	if errA != nil || errB != nil {
		return true
	}
	return !bytes.Equal(a, b)
}

// normalizeScheduling gives the stored form of a schedule: RemoteOnly implies
// AllowRemote, an empty timezone is UTC, and missing hours are empty. StoryKeep sends a
// never-saved schedule as UTC, {} and [] while the backend holds "", null and null.
func normalizeScheduling(s types.Scheduling) types.Scheduling {
	if s.RemoteOnly {
		s.AllowRemote = true
	}
	s.Timezone = strings.TrimSpace(s.Timezone)
	if s.Timezone == "" {
		s.Timezone = "UTC"
	}
	if len(s.BusinessHours) == 0 {
		s.BusinessHours = map[string]types.TimeBlock{}
	}
	if len(s.UnavailableHours) == 0 {
		s.UnavailableHours = []types.TimeBlock{}
	}
	return s
}

// cardColourPattern is a social card colour: #rrggbb, as a colour picker gives it.
var cardColourPattern = regexp.MustCompile("^#[a-fA-F0-9]{6}$")

func invalid(field, format string, args ...any) error {
	return &BrandUpdateError{Field: field, Message: fmt.Sprintf(format, args...)}
}

// parseBrandColours reads BRAND_COLOURS: eight comma-separated six-digit hex colours,
// each trimmed, without '#'.
func parseBrandColours(value string) ([]string, error) {
	colors := strings.Split(value, ",")
	if len(colors) != 8 {
		return nil, fmt.Errorf("expected 8 brand colors, got %d", len(colors))
	}
	for i, color := range colors {
		color = strings.TrimSpace(color)
		if !hexColourPattern.MatchString(color) {
			return nil, fmt.Errorf("invalid hex color at position %d: %s", i+1, color)
		}
		colors[i] = color
	}
	return colors, nil
}

func normalizedColours(value string) string {
	parts := strings.Split(value, ",")
	for i := range parts {
		parts[i] = strings.TrimSpace(parts[i])
	}
	return strings.Join(parts, ",")
}

// validateSiteURL accepts an absolute https URL with no path beyond "/", no query,
// fragment or userinfo; http only for localhost and 127.0.0.1. When the tenant has
// registered hosts, the URL's host must be one of them.
func validateSiteURL(value string, domains []string) error {
	value = strings.TrimSpace(value)
	u, err := url.Parse(value)
	if err != nil || u.Host == "" || u.Hostname() == "" {
		return invalid("SITE_URL", "SITE_URL must be an absolute URL, like https://example.com")
	}
	if u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || (u.Path != "" && u.Path != "/") {
		return invalid("SITE_URL", "SITE_URL must be the site address only, with no path, query or user")
	}
	host := strings.ToLower(u.Hostname())
	switch u.Scheme {
	case "https":
	case "http":
		if host != "localhost" && host != "127.0.0.1" {
			return invalid("SITE_URL", "SITE_URL must use https")
		}
	default:
		return invalid("SITE_URL", "SITE_URL must use https")
	}
	if hosts := registeredHosts(domains); len(hosts) > 0 && !containsString(hosts, host) {
		return invalid("SITE_URL", "SITE_URL must be one of the site's registered domains")
	}
	return nil
}

// validateSocials accepts comma-separated "key|url" or "key|url|title" entries whose
// URL is https, http (with a host) or mailto.
func validateSocials(value string) error {
	for _, entry := range strings.Split(value, ",") {
		if strings.TrimSpace(entry) == "" {
			continue
		}
		parts := strings.Split(entry, "|")
		if len(parts) != 2 && len(parts) != 3 || strings.TrimSpace(parts[0]) == "" {
			return invalid("SOCIALS", "SOCIALS entries must be platform|url")
		}
		u, err := url.Parse(strings.TrimSpace(parts[1]))
		if err != nil {
			return invalid("SOCIALS", "SOCIALS links must be https, http or mailto URLs")
		}
		switch strings.ToLower(u.Scheme) {
		case "https", "http":
			if u.Host == "" {
				return invalid("SOCIALS", "SOCIALS links must be https, http or mailto URLs")
			}
		case "mailto":
			if u.Opaque == "" {
				return invalid("SOCIALS", "SOCIALS links must be https, http or mailto URLs")
			}
		default:
			return invalid("SOCIALS", "SOCIALS links must be https, http or mailto URLs")
		}
	}
	return nil
}

func lookupExists(field string, check func(string) (bool, error), slug, what string) error {
	if check == nil {
		return fmt.Errorf("%s: no lookup", field)
	}
	exists, err := check(slug)
	if err != nil {
		return fmt.Errorf("%s lookup: %w", field, err)
	}
	if !exists {
		return invalid(field, "%s must be the slug of an existing %s", field, what)
	}
	return nil
}

// The setup steps are StoryKeep's own (utils/setupSteps.ts); here a step is only a name
// of a safe form, and there are never many.
var setupStepPattern = regexp.MustCompile(`^[a-z][a-zA-Z0-9.-]{0,40}$`)

const maxSetupSkipped = 60

// kindWebsite is the one kind of story that is no feature: a website and nothing more.
const kindWebsite = "website"

var brandFields = []brandField{
	{key: "THEME", role: brandRoleEditor,
		changed: func(c *types.BrandConfig, r *BrandConfigUpdateRequest) bool { return stringChanged(r.Theme, c.Theme) },
		validate: func(r *BrandConfigUpdateRequest, _ []string, _ BrandLookups) error {
			if !brandThemes[strings.TrimSpace(r.Theme)] {
				return invalid("THEME", "THEME must be one of light, light-bw, light-bold, dark, dark-bw, dark-bold")
			}
			return nil
		}},
	{key: "BRAND_COLOURS", role: brandRoleEditor,
		changed: func(c *types.BrandConfig, r *BrandConfigUpdateRequest) bool {
			return r.BrandColours != "" && normalizedColours(r.BrandColours) != normalizedColours(c.BrandColours)
		},
		validate: func(r *BrandConfigUpdateRequest, _ []string, _ BrandLookups) error {
			if _, err := parseBrandColours(r.BrandColours); err != nil {
				return invalid("BRAND_COLOURS", "BRAND_COLOURS: %v", err)
			}
			return nil
		}},
	{key: "WORDMARK_MODE", role: brandRoleEditor,
		changed: func(c *types.BrandConfig, r *BrandConfigUpdateRequest) bool {
			return stringChanged(r.WordmarkMode, c.WordmarkMode)
		},
		validate: func(r *BrandConfigUpdateRequest, _ []string, _ BrandLookups) error {
			if !brandWordmarkModes[strings.TrimSpace(r.WordmarkMode)] {
				return invalid("WORDMARK_MODE", "WORDMARK_MODE must be default, wordmark, logo or name")
			}
			return nil
		}},
	{key: "SLOGAN", role: brandRoleEditor,
		changed: func(c *types.BrandConfig, r *BrandConfigUpdateRequest) bool { return textChanged(r.Slogan, c.Slogan) }},
	{key: "FOOTER", role: brandRoleEditor,
		changed: func(c *types.BrandConfig, r *BrandConfigUpdateRequest) bool { return textChanged(r.Footer, c.Footer) }},
	{key: "SITE_LANG", role: brandRoleEditor,
		changed: func(c *types.BrandConfig, r *BrandConfigUpdateRequest) bool {
			return stringChanged(r.SiteLang, c.SiteLang)
		},
		validate: func(r *BrandConfigUpdateRequest, _ []string, _ BrandLookups) error {
			if !siteLangPattern.MatchString(strings.TrimSpace(r.SiteLang)) {
				return invalid("SITE_LANG", "SITE_LANG must be a language tag, like en, fr or pt-BR")
			}
			return nil
		}},
	{key: "OGTITLE", role: brandRoleEditor,
		changed: func(c *types.BrandConfig, r *BrandConfigUpdateRequest) bool {
			return stringChanged(r.OGTitle, c.OGTitle)
		}},
	{key: "OGAUTHOR", role: brandRoleEditor,
		changed: func(c *types.BrandConfig, r *BrandConfigUpdateRequest) bool {
			return stringChanged(r.OGAuthor, c.OGAuthor)
		}},
	{key: "OGDESC", role: brandRoleEditor,
		changed: func(c *types.BrandConfig, r *BrandConfigUpdateRequest) bool { return stringChanged(r.OGDesc, c.OGDesc) }},
	{key: "OGCARD_BG", role: brandRoleEditor,
		changed: func(c *types.BrandConfig, r *BrandConfigUpdateRequest) bool {
			return stringChanged(r.OGCardBg, c.OGCardBg)
		},
		validate: func(r *BrandConfigUpdateRequest, _ []string, _ BrandLookups) error {
			if !(cardColourPattern.MatchString(r.OGCardBg)) {
				return invalid("OGCARD_BG", "OGCARD_BG must be a colour like #1f2937")
			}
			return nil
		}},
	{key: "OGCARD_TEXT", role: brandRoleEditor,
		changed: func(c *types.BrandConfig, r *BrandConfigUpdateRequest) bool {
			return stringChanged(r.OGCardText, c.OGCardText)
		},
		validate: func(r *BrandConfigUpdateRequest, _ []string, _ BrandLookups) error {
			if !(cardColourPattern.MatchString(r.OGCardText)) {
				return invalid("OGCARD_TEXT", "OGCARD_TEXT must be a colour like #ffffff")
			}
			return nil
		}},
	{key: "OGCARD_LOGO", role: brandRoleEditor,
		changed: func(c *types.BrandConfig, r *BrandConfigUpdateRequest) bool {
			return stringChanged(r.OGCardLogo, c.OGCardLogo)
		},
		validate: func(r *BrandConfigUpdateRequest, _ []string, _ BrandLookups) error {
			if !(r.OGCardLogo == "true" || r.OGCardLogo == "false") {
				return invalid("OGCARD_LOGO", "OGCARD_LOGO must be true or false")
			}
			return nil
		}},
	{key: "SOCIALS", role: brandRoleEditor,
		changed: func(c *types.BrandConfig, r *BrandConfigUpdateRequest) bool {
			return stringChanged(r.Socials, c.Socials)
		},
		validate: func(r *BrandConfigUpdateRequest, _ []string, _ BrandLookups) error {
			return validateSocials(r.Socials)
		}},
	{key: "LOGO", role: brandRoleEditor,
		changed: func(c *types.BrandConfig, r *BrandConfigUpdateRequest) bool {
			return assetChanged(r.Logo, r.LogoBase64, c.Logo)
		}},
	{key: "WORDMARK", role: brandRoleEditor,
		changed: func(c *types.BrandConfig, r *BrandConfigUpdateRequest) bool {
			return assetChanged(r.Wordmark, r.WordmarkBase64, c.Wordmark)
		}},
	{key: "FAVICON", role: brandRoleEditor,
		changed: func(c *types.BrandConfig, r *BrandConfigUpdateRequest) bool {
			return assetChanged(r.Favicon, r.FaviconBase64, c.Favicon)
		}},
	{key: "OG", role: brandRoleEditor,
		changed: func(c *types.BrandConfig, r *BrandConfigUpdateRequest) bool {
			return assetChanged(r.OG, r.OGBase64, c.OG)
		}},
	{key: "OGLOGO", role: brandRoleEditor,
		changed: func(c *types.BrandConfig, r *BrandConfigUpdateRequest) bool {
			return assetChanged(r.OGLogo, r.OGLogoBase64, c.OGLogo)
		}},
	{key: "KNOWN_RESOURCES", role: brandRoleEditor,
		changed: func(c *types.BrandConfig, r *BrandConfigUpdateRequest) bool {
			return r.KnownResources != nil && jsonChanged(r.KnownResources, c.KnownResources)
		}},
	{key: "DESIGN_LIBRARY", role: brandRoleEditor,
		changed: func(c *types.BrandConfig, r *BrandConfigUpdateRequest) bool {
			return r.DesignLibrary != nil && jsonChanged(r.DesignLibrary, c.DesignLibrary)
		}},
	{key: "SHOW_SHOPIFY_HELPER", role: brandRoleEditor,
		changed: func(c *types.BrandConfig, r *BrandConfigUpdateRequest) bool {
			return boolChanged(r.ShowShopifyHelper, c.ShowShopifyHelper)
		}},
	{key: "STORYKEEPER_KINDS", role: brandRoleAdmin,
		changed: func(c *types.BrandConfig, r *BrandConfigUpdateRequest) bool {
			return r.StorykeeperKinds != nil && (c.StorykeeperKinds == nil || !slices.Equal(*r.StorykeeperKinds, *c.StorykeeperKinds))
		},
		validate: func(r *BrandConfigUpdateRequest, _ []string, _ BrandLookups) error {
			seen := map[string]bool{}
			for _, kind := range *r.StorykeeperKinds {
				if seen[kind] || kind != kindWebsite && !slices.Contains(tenant.Features, tenant.Feature(kind)) {
					return invalid("STORYKEEPER_KINDS", "STORYKEEPER_KINDS must name features or \"website\", each once")
				}
				seen[kind] = true
			}
			return nil
		}},
	{key: "SETUP_SKIPPED", role: brandRoleEditor,
		changed: func(c *types.BrandConfig, r *BrandConfigUpdateRequest) bool {
			return r.SetupSkipped != nil && !slices.Equal(*r.SetupSkipped, c.SetupSkipped)
		},
		validate: func(r *BrandConfigUpdateRequest, _ []string, _ BrandLookups) error {
			if len(*r.SetupSkipped) > maxSetupSkipped {
				return invalid("SETUP_SKIPPED", "SETUP_SKIPPED holds too many steps")
			}
			for _, step := range *r.SetupSkipped {
				if !setupStepPattern.MatchString(step) {
					return invalid("SETUP_SKIPPED", "SETUP_SKIPPED must hold setup step names")
				}
			}
			return nil
		}},
	{key: "HOME_SLUG", role: brandRoleEditor,
		changed: func(c *types.BrandConfig, r *BrandConfigUpdateRequest) bool {
			return stringChanged(r.HomeSlug, c.HomeSlug)
		},
		validate: func(r *BrandConfigUpdateRequest, _ []string, lookups BrandLookups) error {
			if !slugRegex.MatchString(r.HomeSlug) {
				return invalid("HOME_SLUG", "HOME_SLUG must be lower-case letters, digits and hyphens")
			}
			return lookupExists("HOME_SLUG", lookups.StoryFragmentSlugExists, r.HomeSlug, "published page")
		}},
	{key: "TRACTSTACK_HOME_SLUG", role: brandRoleAdmin,
		changed: func(c *types.BrandConfig, r *BrandConfigUpdateRequest) bool {
			return stringChanged(r.TractStackHomeSlug, c.TractStackHomeSlug)
		},
		validate: func(r *BrandConfigUpdateRequest, _ []string, lookups BrandLookups) error {
			return lookupExists("TRACTSTACK_HOME_SLUG", lookups.TractStackSlugExists, r.TractStackHomeSlug, "tractstack")
		}},
	{key: "GTAG", role: brandRoleAdmin,
		changed: func(c *types.BrandConfig, r *BrandConfigUpdateRequest) bool { return stringChanged(r.GTag, c.Gtag) }},
	{key: "OPEN_DEMO", role: brandRoleAdmin,
		changed: func(c *types.BrandConfig, r *BrandConfigUpdateRequest) bool {
			return boolChanged(r.OpenDemo, c.OpenDemo)
		}},
	{key: "SCHEDULING", role: brandRoleAdmin,
		changed: func(c *types.BrandConfig, r *BrandConfigUpdateRequest) bool {
			return r.Scheduling != nil && !reflect.DeepEqual(normalizeScheduling(*r.Scheduling), normalizeScheduling(c.Scheduling))
		},
		validate: func(r *BrandConfigUpdateRequest, _ []string, _ BrandLookups) error {
			s := normalizeScheduling(*r.Scheduling)
			if _, err := time.LoadLocation(s.Timezone); err != nil {
				return invalid("SCHEDULING", "SCHEDULING timezone %q is not a known time zone", s.Timezone)
			}
			if s.BufferGapsMinutes < 0 || s.MaxLengthMinutes < 0 {
				return invalid("SCHEDULING", "SCHEDULING minutes must not be negative")
			}
			return nil
		}},
	{key: "SITE_URL", role: brandRoleMain,
		changed: func(c *types.BrandConfig, r *BrandConfigUpdateRequest) bool {
			return stringChanged(r.SiteURL, c.SiteURL)
		},
		validate: func(r *BrandConfigUpdateRequest, domains []string, _ BrandLookups) error {
			return validateSiteURL(r.SiteURL, domains)
		}},
	{key: "ADMIN_EMAIL", role: brandRoleMain,
		changed: func(c *types.BrandConfig, r *BrandConfigUpdateRequest) bool {
			return stringChanged(r.AdminEmail, c.AdminEmail)
		}},
	{key: "ADMIN_EMAIL_NAME", role: brandRoleMain,
		changed: func(c *types.BrandConfig, r *BrandConfigUpdateRequest) bool {
			return stringChanged(r.AdminEmailName, c.AdminEmailName)
		}},
}

func principalBrandRole(p *AdminPrincipal) BrandRole {
	if p == nil {
		return brandRoleNone
	}
	switch p.Role {
	case "admin":
		if p.IsMain {
			return brandRoleMain
		}
		return brandRoleAdmin
	case "editor":
		return brandRoleEditor
	}
	return brandRoleNone
}

func brandRoleMessage(field string, role BrandRole) string {
	switch role {
	case brandRoleMain:
		return "Only the main site admin can change " + field
	case brandRoleAdmin:
		return "Only an admin can change " + field
	}
	return "Not allowed to change " + field
}

// AuthoriseBrandUpdate decides a brand update before anything is written. A field is
// changed when the request carries it (under updateBrandConfigFields' merge rules) and
// its normalised value differs from the stored one, so a writer that echoes the whole
// config changes only what it edited. Every changed field must be within the caller's
// role (else a 403 BrandUpdateError naming it; a nil principal has no role), and then
// meet its rule (else a 400 BrandUpdateError). SITE_INIT and STYLES_VER need no role:
// SITE_INIT can only become true and STYLES_VER only increases. It returns the keys of
// the changed fields.
func AuthoriseBrandUpdate(p *AdminPrincipal, current *types.BrandConfig, req *BrandConfigUpdateRequest, domains []string, lookups BrandLookups) ([]string, error) {
	role := principalBrandRole(p)
	var changed []*brandField
	for i := range brandFields {
		field := &brandFields[i]
		if field.changed(current, req) {
			changed = append(changed, field)
		}
	}
	keys := make([]string, 0, len(changed))
	for _, field := range changed {
		if role < field.role {
			return nil, &BrandUpdateError{Field: field.key, Forbidden: true, Message: brandRoleMessage(field.key, field.role)}
		}
		keys = append(keys, field.key)
	}
	for _, field := range changed {
		if field.validate == nil {
			continue
		}
		if err := field.validate(req, domains, lookups); err != nil {
			return nil, err
		}
	}
	return keys, nil
}

// IsBrandUpdateError reports whether err is a refused brand update, and which.
func IsBrandUpdateError(err error) (*BrandUpdateError, bool) {
	var e *BrandUpdateError
	if errors.As(err, &e) {
		return e, true
	}
	return nil, false
}
