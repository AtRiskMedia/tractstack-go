package services

import (
	"testing"

	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/caching/types"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
)

var (
	brandEditor    = &AdminPrincipal{Role: "editor"}
	brandAdmin     = &AdminPrincipal{Role: "admin"}
	brandMainAdmin = &AdminPrincipal{Role: "admin", IsMain: true}
)

func boolPtr(b bool) *bool { return &b }

// storedBrand is a brand config as a site holds it, with a never-saved schedule
// (empty timezone, no hours) as the backend stores one.
func storedBrand() *types.BrandConfig {
	return &types.BrandConfig{
		SiteInit:           true,
		WordmarkMode:       "logo",
		HomeSlug:           "home",
		TractStackHomeSlug: "HELLO",
		Theme:              "light-bold",
		BrandColours:       "10120d,fcfcfc,f58333,c8df8c,293f58,a7b1b7,393d34,e3e3e3",
		Socials:            "github|https://github.com/atriskmedia",
		SiteURL:            "http://localhost:4321",
		SiteLang:           "en",
		Slogan:             "Build Smart Tracts",
		Footer:             "Build Smart Tracts",
		Gtag:               "G-N79691H6HK",
		Logo:               "/media/images/brand/logo.svg",
		AdminEmail:         "a@example.com",
		AdminEmailName:     "Site",
		Scheduling:         types.Scheduling{MaxLengthMinutes: 180},
	}
}

// echo is what every StoryKeep writer sends: the whole stored config (asset paths
// included), with the schedule as convertToLocalState fills a never-saved one.
func echo(b *types.BrandConfig) *BrandConfigUpdateRequest {
	s := b.Scheduling
	s.Timezone = "UTC"
	s.BusinessHours = map[string]types.TimeBlock{}
	s.UnavailableHours = []types.TimeBlock{}
	return &BrandConfigUpdateRequest{
		BrandColours: b.BrandColours, Theme: b.Theme, SiteInit: boolPtr(true), WordmarkMode: b.WordmarkMode,
		HomeSlug: b.HomeSlug, TractStackHomeSlug: b.TractStackHomeSlug, OpenDemo: boolPtr(b.OpenDemo),
		SiteURL: b.SiteURL, SiteLang: b.SiteLang, Slogan: &b.Slogan, Footer: &b.Footer, AdminEmail: b.AdminEmail, AdminEmailName: b.AdminEmailName,
		OGTitle: b.OGTitle, OGAuthor: b.OGAuthor, OGDesc: b.OGDesc, GTag: b.Gtag, Socials: b.Socials,
		Logo: strPtr(b.Logo), Wordmark: strPtr(b.Wordmark), OG: strPtr(b.OG), OGLogo: strPtr(b.OGLogo), Favicon: strPtr(b.Favicon),
		StylesVer: b.StylesVer, Scheduling: &s, ShowShopifyHelper: boolPtr(b.ShowShopifyHelper),
	}
}

func noLookups() BrandLookups {
	exists := func(string) (bool, error) { return true, nil }
	return BrandLookups{StoryFragmentSlugExists: exists, TractStackSlugExists: exists}
}

func wantRefused(t *testing.T, err error, field string, forbidden bool) {
	t.Helper()
	refused, ok := IsBrandUpdateError(err)
	if !ok {
		t.Fatalf("err = %v, want a refused %s", err, field)
	}
	if refused.Field != field || refused.Forbidden != forbidden {
		t.Fatalf("refused %s (forbidden %v): %s; want %s (forbidden %v)", refused.Field, refused.Forbidden, refused.Message, field, forbidden)
	}
}

func TestAuthoriseBrandUpdate_EditorChangesSiteURL_Forbidden(t *testing.T) {
	req := echo(storedBrand())
	req.SiteURL = "https://attacker.example"
	_, err := AuthoriseBrandUpdate(brandEditor, storedBrand(), req, []string{"*"}, noLookups())
	wantRefused(t, err, "SITE_URL", true)
}

func TestAuthoriseBrandUpdate_EditorChangesAdminEmail_Forbidden(t *testing.T) {
	for _, change := range []func(*BrandConfigUpdateRequest){
		func(r *BrandConfigUpdateRequest) { r.AdminEmail = "attacker@example.com" },
		func(r *BrandConfigUpdateRequest) { r.AdminEmailName = "Attacker" },
	} {
		req := echo(storedBrand())
		change(req)
		_, err := AuthoriseBrandUpdate(brandEditor, storedBrand(), req, []string{"*"}, noLookups())
		if refused, ok := IsBrandUpdateError(err); !ok || !refused.Forbidden {
			t.Errorf("err = %v, want 403", err)
		}
	}
}

func TestAuthoriseBrandUpdate_NonMainAdminChangesAdminEmail_Forbidden(t *testing.T) {
	cases := map[string]func(*BrandConfigUpdateRequest){
		"ADMIN_EMAIL":      func(r *BrandConfigUpdateRequest) { r.AdminEmail = "other@example.com" },
		"ADMIN_EMAIL_NAME": func(r *BrandConfigUpdateRequest) { r.AdminEmailName = "Other" },
		"SITE_URL":         func(r *BrandConfigUpdateRequest) { r.SiteURL = "https://other.example" },
	}
	for field, change := range cases {
		req := echo(storedBrand())
		change(req)
		_, err := AuthoriseBrandUpdate(brandAdmin, storedBrand(), req, []string{"*"}, noLookups())
		wantRefused(t, err, field, true)
		if _, err := AuthoriseBrandUpdate(brandMainAdmin, storedBrand(), req, []string{"*"}, noLookups()); err != nil {
			t.Errorf("main admin changing %s: %v", field, err)
		}
	}
	// An admin may change the admin-level fields.
	req := echo(storedBrand())
	req.GTag = "G-OTHER"
	req.OpenDemo = boolPtr(true)
	req.Scheduling.BufferGapsMinutes = 15
	if _, err := AuthoriseBrandUpdate(brandAdmin, storedBrand(), req, []string{"*"}, noLookups()); err != nil {
		t.Errorf("admin changing GTAG, OPEN_DEMO, SCHEDULING: %v", err)
	}
	_, err := AuthoriseBrandUpdate(brandEditor, storedBrand(), req, []string{"*"}, noLookups())
	if refused, ok := IsBrandUpdateError(err); !ok || !refused.Forbidden {
		t.Errorf("editor changing admin fields: %v, want 403", err)
	}
}

func TestAuthoriseBrandUpdate_EditorEchoUnchangedAdminFields_Allowed(t *testing.T) {
	req := echo(storedBrand())
	req.Slogan = text("Build Smart Tracts smoke")
	changed, err := AuthoriseBrandUpdate(brandEditor, storedBrand(), req, []string{"*"}, noLookups())
	if err != nil {
		t.Fatalf("editor slogan save: %v", err)
	}
	if len(changed) != 1 || changed[0] != "SLOGAN" {
		t.Errorf("changed = %v, want [SLOGAN]", changed)
	}
	// The hydration home-slug step echoes SITE_INIT false: ignored, never refused.
	req = echo(storedBrand())
	req.SiteInit = boolPtr(false)
	if _, err := AuthoriseBrandUpdate(brandEditor, storedBrand(), req, []string{"*"}, noLookups()); err != nil {
		t.Errorf("SITE_INIT false echo: %v", err)
	}
	// With no principal, no field may change.
	_, err = AuthoriseBrandUpdate(nil, storedBrand(), echo(storedBrand()), []string{"*"}, noLookups())
	if err != nil {
		t.Errorf("unchanged echo with no principal: %v", err)
	}
	req = echo(storedBrand())
	req.Slogan = text("x")
	_, err = AuthoriseBrandUpdate(nil, storedBrand(), req, []string{"*"}, noLookups())
	wantRefused(t, err, "SLOGAN", true)
}

func TestAuthoriseBrandUpdate_TrimmedAndNilVsEmptyEcho_Unchanged(t *testing.T) {
	stored := storedBrand()
	stored.AdminEmail = " a@example.com "
	stored.AdminEmailName = "Site "
	stored.SiteURL = "http://localhost:4321 "
	stored.Scheduling = types.Scheduling{Timezone: "", MaxLengthMinutes: 180, RemoteOnly: true}
	req := echo(storedBrand())
	req.Scheduling = &types.Scheduling{Timezone: "UTC", MaxLengthMinutes: 180, RemoteOnly: true, AllowRemote: true,
		BusinessHours: map[string]types.TimeBlock{}, UnavailableHours: []types.TimeBlock{}}
	changed, err := AuthoriseBrandUpdate(brandEditor, stored, req, []string{"*"}, noLookups())
	if err != nil || len(changed) != 0 {
		t.Errorf("trimmed and never-saved echo: changed %v, err %v; want nothing", changed, err)
	}
}

func TestAuthoriseBrandUpdate_ForeignSiteURL_Rejected(t *testing.T) {
	domains := []string{"acme.node.example", "node.example"}
	stored := storedBrand()
	stored.SiteURL = "https://acme.node.example"
	for _, value := range []string{
		"https://attacker.example",
		"https://acme.node.example/path",
		"https://acme.node.example?x=1",
		"https://user@acme.node.example",
		"http://acme.node.example",
		"javascript:alert(1)",
		"acme.node.example",
	} {
		req := echo(stored)
		req.SiteURL = value
		_, err := AuthoriseBrandUpdate(brandMainAdmin, stored, req, domains, noLookups())
		if refused, ok := IsBrandUpdateError(err); !ok || refused.Forbidden || refused.Field != "SITE_URL" {
			t.Errorf("SITE_URL %q: %v, want 400", value, err)
		}
	}
	req := echo(stored)
	req.SiteURL = "https://node.example/"
	if _, err := AuthoriseBrandUpdate(brandMainAdmin, stored, req, domains, noLookups()); err != nil {
		t.Errorf("registered SITE_URL: %v", err)
	}
}

func TestAuthoriseBrandUpdate_WildcardTenantLocalhostSiteURL_Accepted(t *testing.T) {
	stored := storedBrand()
	stored.SiteURL = "https://old.example"
	for _, domains := range [][]string{{"*"}, nil, {"http://localhost:4321"}} {
		for _, value := range []string{"http://localhost:4321", "https://example.com", "http://127.0.0.1:4321/"} {
			req := echo(stored)
			req.SiteURL = value
			if _, err := AuthoriseBrandUpdate(brandMainAdmin, stored, req, domains, noLookups()); err != nil {
				t.Errorf("domains %v, SITE_URL %q: %v", domains, value, err)
			}
		}
	}
}

func TestAuthoriseBrandUpdate_InvalidValue_Rejected(t *testing.T) {
	for _, tc := range []struct {
		name      string
		set       func(req *BrandConfigUpdateRequest)
		principal *AdminPrincipal
		field     string
	}{
		{"theme", func(req *BrandConfigUpdateRequest) { req.Theme = "Default" }, brandEditor, "THEME"},
		{"wordmark mode", func(req *BrandConfigUpdateRequest) { req.WordmarkMode = "banner" }, brandEditor, "WORDMARK_MODE"},
		{"brand colours", func(req *BrandConfigUpdateRequest) { req.BrandColours = "10120d,fcfcfc" }, brandEditor, "BRAND_COLOURS"},
		{"scheduling timezone", func(req *BrandConfigUpdateRequest) { req.Scheduling.Timezone = "Mars/Olympus" }, brandAdmin, "SCHEDULING"},
		{"scheduling buffer", func(req *BrandConfigUpdateRequest) { req.Scheduling.BufferGapsMinutes = -5 }, brandAdmin, "SCHEDULING"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := echo(storedBrand())
			tc.set(req)
			_, err := AuthoriseBrandUpdate(tc.principal, storedBrand(), req, []string{"*"}, noLookups())
			wantRefused(t, err, tc.field, false)
		})
	}
}

// SITE_LANG is the editor's, like the slogan: a well-formed language tag is accepted
// and anything else is a 400.
func TestAuthoriseBrandUpdate_SiteLang(t *testing.T) {
	for _, value := range []string{"fr", "fr-CA", "pt-BR", "fil", "zh-Hant", "zh-Hant-TW", "es-419", " de "} {
		req := echo(storedBrand())
		req.SiteLang = value
		changed, err := AuthoriseBrandUpdate(brandEditor, storedBrand(), req, []string{"*"}, noLookups())
		if err != nil || len(changed) != 1 || changed[0] != "SITE_LANG" {
			t.Errorf("editor setting SITE_LANG %q: changed %v, err %v", value, changed, err)
		}
	}
	for _, value := range []string{"french", "EN", "en-us", "en_US", "fr-ca", "e", "en-", "en-CA-x", "zh-hant", "en-1234",
		`en" onload="alert(1)`, "en\nfr", "<script>", "en fr", "fr,en", "*"} {
		req := echo(storedBrand())
		req.SiteLang = value
		_, err := AuthoriseBrandUpdate(brandEditor, storedBrand(), req, []string{"*"}, noLookups())
		wantRefused(t, err, "SITE_LANG", false)
	}

	// With no principal the language may not change; an echo of the stored value, or
	// no value at all, changes nothing.
	req := echo(storedBrand())
	req.SiteLang = "fr"
	_, err := AuthoriseBrandUpdate(nil, storedBrand(), req, []string{"*"}, noLookups())
	wantRefused(t, err, "SITE_LANG", true)
	for _, value := range []string{"en", " en ", ""} {
		req := echo(storedBrand())
		req.SiteLang = value
		if changed, err := AuthoriseBrandUpdate(nil, storedBrand(), req, []string{"*"}, noLookups()); err != nil || len(changed) != 0 {
			t.Errorf("SITE_LANG %q echoed: changed %v, err %v; want nothing", value, changed, err)
		}
	}
}

// A sent SITE_LANG is stored trimmed; an empty one keeps what is stored.
func TestProcessBrandConfigUpdate_SiteLang(t *testing.T) {
	c := NewConfigService(nil)
	updated, _, err := c.ProcessBrandConfigUpdate(t.TempDir(), &BrandConfigUpdateRequest{SiteLang: " fr-CA "}, storedBrand())
	if err != nil {
		t.Fatal(err)
	}
	if updated.SiteLang != "fr-CA" {
		t.Errorf("SITE_LANG = %q, want fr-CA", updated.SiteLang)
	}
	updated, _, err = c.ProcessBrandConfigUpdate(t.TempDir(), &BrandConfigUpdateRequest{Slogan: text("x")}, updated)
	if err != nil {
		t.Fatal(err)
	}
	if updated.SiteLang != "fr-CA" {
		t.Errorf("SITE_LANG after a save without it = %q, want fr-CA", updated.SiteLang)
	}
}

func TestAuthoriseBrandUpdate_JavascriptSocial_Rejected(t *testing.T) {
	for _, value := range []string{"github|javascript:alert(1)", "x|data:text/html,hi", "mail", "|https://a.example"} {
		req := echo(storedBrand())
		req.Socials = value
		_, err := AuthoriseBrandUpdate(brandEditor, storedBrand(), req, []string{"*"}, noLookups())
		wantRefused(t, err, "SOCIALS", false)
	}
	req := echo(storedBrand())
	req.Socials = "github|https://github.com/x,mail|mailto:a@example.com,x|http://x.example|Title"
	if _, err := AuthoriseBrandUpdate(brandEditor, storedBrand(), req, []string{"*"}, noLookups()); err != nil {
		t.Errorf("valid socials: %v", err)
	}
}

func TestAuthoriseBrandUpdate_UnknownHomeSlug_Rejected(t *testing.T) {
	lookups := BrandLookups{
		StoryFragmentSlugExists: func(slug string) (bool, error) { return slug == "about", nil },
		TractStackSlugExists:    func(slug string) (bool, error) { return slug == "HELLO", nil },
	}
	for _, value := range []string{"missing", "Home", "home page"} {
		req := echo(storedBrand())
		req.HomeSlug = value
		_, err := AuthoriseBrandUpdate(brandEditor, storedBrand(), req, []string{"*"}, lookups)
		wantRefused(t, err, "HOME_SLUG", false)
	}
	req := echo(storedBrand())
	req.HomeSlug = "about"
	changed, err := AuthoriseBrandUpdate(brandEditor, storedBrand(), req, []string{"*"}, lookups)
	if err != nil || len(changed) != 1 || changed[0] != "HOME_SLUG" {
		t.Errorf("editor setting an existing home page: %v, %v", changed, err)
	}
	req = echo(storedBrand())
	req.TractStackHomeSlug = "NOPE"
	_, err = AuthoriseBrandUpdate(brandAdmin, storedBrand(), req, []string{"*"}, lookups)
	wantRefused(t, err, "TRACTSTACK_HOME_SLUG", false)
}

func TestAuthoriseBrandUpdate_LegacyThemeEcho_Allowed(t *testing.T) {
	stored := storedBrand()
	stored.Theme = "Default"
	stored.Socials = "x|javascript:void(0)"
	req := echo(stored)
	req.Slogan = text("New slogan")
	if _, err := AuthoriseBrandUpdate(brandEditor, stored, req, []string{"*"}, noLookups()); err != nil {
		t.Errorf("legacy values echoed with a slogan change: %v", err)
	}
}

func TestProcessBrandConfigUpdate_SiteInitFalseIgnored(t *testing.T) {
	c := NewConfigService(nil)
	stored := storedBrand()
	updated, _, err := c.ProcessBrandConfigUpdate(t.TempDir(), &BrandConfigUpdateRequest{SiteInit: boolPtr(false)}, stored)
	if err != nil {
		t.Fatal(err)
	}
	if !updated.SiteInit {
		t.Error("SITE_INIT false reopened setup")
	}
}

func TestProcessBrandConfigUpdate_SiteInitTrueSets(t *testing.T) {
	c := NewConfigService(nil)
	stored := storedBrand()
	stored.SiteInit = false
	updated, _, err := c.ProcessBrandConfigUpdate(t.TempDir(), &BrandConfigUpdateRequest{SiteInit: boolPtr(true)}, stored)
	if err != nil {
		t.Fatal(err)
	}
	if !updated.SiteInit {
		t.Error("SITE_INIT true did not complete initialization")
	}
}

func TestProcessBrandConfigUpdate_ShowShopifyHelperPersists(t *testing.T) {
	c := NewConfigService(nil)
	stored := storedBrand()
	stored.ShowShopifyHelper = true
	updated, _, err := c.ProcessBrandConfigUpdate(t.TempDir(), &BrandConfigUpdateRequest{ShowShopifyHelper: boolPtr(false)}, stored)
	if err != nil {
		t.Fatal(err)
	}
	if updated.ShowShopifyHelper {
		t.Error("dismissing the Shopify helper did not persist")
	}
	updated, _, _ = c.ProcessBrandConfigUpdate(t.TempDir(), &BrandConfigUpdateRequest{}, stored)
	if !updated.ShowShopifyHelper {
		t.Error("an omitted SHOW_SHOPIFY_HELPER changed the stored value")
	}
}

func siteBaseContext(siteURL string, domains ...string) *tenant.Context {
	return &tenant.Context{
		TenantID: "default",
		Config:   &tenant.Config{TenantID: "default", BrandConfig: &types.BrandConfig{SiteURL: siteURL}},
		Domains:  domains,
	}
}

func TestTenantSiteBase_PrefersMatchingSiteURL(t *testing.T) {
	ctx := siteBaseContext("https://www.acme.example/", "acme.example", "www.acme.example")
	if got := TenantSiteBase(ctx); got != "https://www.acme.example" {
		t.Errorf("base = %q", got)
	}
}

func TestTenantSiteBase_ForeignSiteURLFallsBackToDomain(t *testing.T) {
	for _, domains := range [][]string{{"acme.node.example", "node.example"}, {"*", "https://acme.node.example:8443"}} {
		ctx := siteBaseContext("https://attacker.example", domains...)
		if got := TenantSiteBase(ctx); got != "https://acme.node.example" {
			t.Errorf("domains %v: base = %q", domains, got)
		}
	}
}

func TestTenantSiteBase_WildcardUsesSiteURL(t *testing.T) {
	for _, domains := range [][]string{{"*"}, nil, {"http://localhost:4321"}, {"localhost", "127.0.0.1"}} {
		ctx := siteBaseContext("http://localhost:4321", domains...)
		if got := TenantSiteBase(ctx); got != "http://localhost:4321" {
			t.Errorf("domains %v: base = %q", domains, got)
		}
	}
}

func TestTenantSiteBase_EmptyWhenNothing(t *testing.T) {
	if got := TenantSiteBase(siteBaseContext("", "*")); got != "" {
		t.Errorf("base = %q, want empty", got)
	}
	if got := TenantSiteBase(&tenant.Context{TenantID: "default", Config: &tenant.Config{}}); got != "" {
		t.Errorf("no brand config: base = %q, want empty", got)
	}
}

func text(value string) *string { return &value }
