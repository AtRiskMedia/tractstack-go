package handlers

import (
	"bytes"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/AtRiskMedia/tractstack-go/internal/application/services"
	"golang.org/x/crypto/bcrypt"
)

// tursoLikeEnv is dev tractstack's shape: Turso on, with its URL and token.
func tursoLikeEnv() map[string]any {
	env := devLikeEnv()
	env["TURSO_ENABLED"] = true
	env["TURSO_DATABASE_URL"] = "libsql://site-org.turso.io"
	env["TURSO_AUTH_TOKEN"] = "turso-token"
	return env
}

func (s *featuresTestSite) envBytes() []byte {
	s.t.Helper()
	data, err := os.ReadFile(filepath.Join(s.dir, "env.json"))
	if err != nil {
		s.t.Fatal(err)
	}
	return data
}

func (s *featuresTestSite) putAdvanced(body map[string]any) int {
	s.t.Helper()
	data, err := json.Marshal(body)
	if err != nil {
		s.t.Fatal(err)
	}
	return s.do(http.MethodPut, "/config/advanced", string(data)).Code
}

func assertTursoSettings(t *testing.T, env map[string]any, enabled bool, url, token string) {
	t.Helper()
	if env["TURSO_ENABLED"] != enabled || env["TURSO_DATABASE_URL"] != url || env["TURSO_AUTH_TOKEN"] != token {
		t.Fatalf("Turso settings changed: enabled %v, URL set %v, token set %v", env["TURSO_ENABLED"], env["TURSO_DATABASE_URL"] != "", env["TURSO_AUTH_TOKEN"] != "")
	}
}

var nonMainAdmin = &services.AdminPrincipal{Role: "admin", IsMain: false, Username: "second"}

func TestUpdateAdvancedConfigOmittedWebhooksKept(t *testing.T) {
	env := devLikeEnv()
	env["USER_SETUP_WEBHOOKS"] = true
	site := newFeaturesTestSite(t, env, devLikeBrand())

	if code := site.putAdvanced(map[string]any{"SHOPIFY_API_VERSION": "2026-01"}); code != http.StatusOK {
		t.Fatalf("PUT = %d", code)
	}
	if site.readJSON("env.json")["USER_SETUP_WEBHOOKS"] != true {
		t.Fatal("a save without USER_SETUP_WEBHOOKS turned it off")
	}
	if code := site.putAdvanced(map[string]any{"USER_SETUP_WEBHOOKS": false}); code != http.StatusOK {
		t.Fatalf("PUT = %d", code)
	}
	if site.readJSON("env.json")["USER_SETUP_WEBHOOKS"] != false {
		t.Fatal("an explicit false was not stored")
	}
}

func TestUpdateAdvancedConfigOmittedYouTubePrivacyKept(t *testing.T) {
	env := devLikeEnv()
	delete(env, "YOUTUBE_CHANNEL_ID")
	site := newFeaturesTestSite(t, env, devLikeBrand())

	if code := site.putAdvanced(map[string]any{"GOOGLE_CALENDAR_ID": "primary"}); code != http.StatusOK {
		t.Fatalf("PUT = %d", code)
	}
	if site.readJSON("env.json")["YOUTUBE_PRIVACY_ACCEPTED"] != true {
		t.Fatal("a save without YOUTUBE_PRIVACY_ACCEPTED withdrew the acceptance")
	}
	if code := site.putAdvanced(map[string]any{"YOUTUBE_PRIVACY_ACCEPTED": false}); code != http.StatusOK {
		t.Fatalf("PUT = %d", code)
	}
	if site.readJSON("env.json")["YOUTUBE_PRIVACY_ACCEPTED"] != false {
		t.Fatal("an explicit false was not stored while no channel is stored")
	}
}

func TestUpdateAdvancedConfigNonMainSecretForbidden(t *testing.T) {
	site := newFeaturesTestSite(t, tursoLikeEnv(), devLikeBrand())
	site.principal = nonMainAdmin
	before := site.envBytes()
	statusBefore := site.do(http.MethodGet, "/config/advanced", "").Body.String()

	for key, value := range map[string]string{
		"AAI_API_KEY":                "new-aai",
		"SHOPIFY_STOREFRONT_TOKEN":   "new-storefront",
		"SHOPIFY_API_SECRET":         "new-secret",
		"SHOPIFY_STORE_DOMAIN":       "other.myshopify.com",
		"RESEND_API_KEY":             "re_new",
		"GOOGLE_OAUTH_CLIENT_ID":     "new-client",
		"GOOGLE_OAUTH_CLIENT_SECRET": "new-client-secret",
		"BUNNY_API_KEY":              "new-bunny",
		"BUNNY_LIBRARY_ID":           "999",
	} {
		// Sent with the fields an untouched form always carries.
		if code := site.putAdvanced(map[string]any{key: value, "USER_SETUP_WEBHOOKS": true, "YOUTUBE_PRIVACY_ACCEPTED": false}); code != http.StatusForbidden {
			t.Errorf("%s from a non-main admin = %d, want 403", key, code)
		}
	}
	if !bytes.Equal(site.envBytes(), before) {
		t.Fatal("a refused request changed env.json")
	}
	if site.do(http.MethodGet, "/config/advanced", "").Body.String() != statusBefore {
		t.Fatal("a refused request changed the configuration status")
	}

	site.principal = nil
	if code := site.putAdvanced(map[string]any{"RESEND_API_KEY": "re_new"}); code != http.StatusForbidden {
		t.Fatalf("signed out = %d, want 403", code)
	}
}

// What convertToBackendFormat sends from an untouched form, plus the any-admin fields.
func TestUpdateAdvancedConfigNonMainNonSecretAllowed(t *testing.T) {
	site := newFeaturesTestSite(t, devLikeEnv(), devLikeBrand())
	site.principal = nonMainAdmin

	if code := site.putAdvanced(map[string]any{"USER_SETUP_WEBHOOKS": false, "YOUTUBE_PRIVACY_ACCEPTED": true}); code != http.StatusOK {
		t.Fatalf("untouched form from a non-main admin = %d, want 200", code)
	}
	if code := site.putAdvanced(map[string]any{
		"SHOPIFY_API_VERSION":      "2026-01",
		"SHOPIFY_ADMIN_SLUG":       "my-shop",
		"GOOGLE_CALENDAR_ID":       "calendar@example.com",
		"USER_SETUP_WEBHOOKS":      true,
		"YOUTUBE_PRIVACY_ACCEPTED": true,
	}); code != http.StatusOK {
		t.Fatalf("non-secret fields from a non-main admin = %d, want 200", code)
	}
	env := site.readJSON("env.json")
	if env["SHOPIFY_API_VERSION"] != "2026-01" || env["SHOPIFY_ADMIN_SLUG"] != "my-shop" || env["GOOGLE_CALENDAR_ID"] != "calendar@example.com" || env["USER_SETUP_WEBHOOKS"] != true {
		t.Fatalf("non-secret fields not stored: %v %v %v %v", env["SHOPIFY_API_VERSION"], env["SHOPIFY_ADMIN_SLUG"], env["GOOGLE_CALENDAR_ID"], env["USER_SETUP_WEBHOOKS"])
	}
}

// Decision 2 (a): no key casing reaches the database settings.
func TestUpdateAdvancedConfigIgnoresDatabaseFields(t *testing.T) {
	sandbox := devLikeEnv()
	sandbox["TURSO_ENABLED"] = false
	sandbox["TURSO_DATABASE_URL"] = "file:local.db"
	sandbox["TURSO_AUTH_TOKEN"] = ""
	for name, env := range map[string]map[string]any{"Turso": tursoLikeEnv(), "sandbox": sandbox} {
		site := newFeaturesTestSite(t, env, devLikeBrand())
		before := site.readJSON("env.json")
		for _, body := range []map[string]any{
			{"turso_database_url": "file:/srv/db/other/tractstack.db", "turso_auth_token": "attacker", "turso_enabled": true},
			{"TURSO_DATABASE_URL": "http://10.0.0.5", "TURSO_AUTH_TOKEN": "attacker", "TURSO_ENABLED": true},
			{"Turso_Enabled": false, "Turso_Database_Url": "libsql://other.turso.io"},
		} {
			if code := site.putAdvanced(body); code != http.StatusOK {
				t.Fatalf("%s: PUT = %d", name, code)
			}
			after := site.readJSON("env.json")
			if after["TURSO_ENABLED"] != before["TURSO_ENABLED"] || after["TURSO_DATABASE_URL"] != before["TURSO_DATABASE_URL"] || after["TURSO_AUTH_TOKEN"] != before["TURSO_AUTH_TOKEN"] {
				t.Fatalf("%s: database settings changed by %v", name, body)
			}
		}
	}
}

// A dev-tractstack-shaped tenant keeps its three Turso values through an unrelated save.
func TestUpdateAdvancedConfigKeepsTursoSettings(t *testing.T) {
	site := newFeaturesTestSite(t, tursoLikeEnv(), devLikeBrand())
	if code := site.putAdvanced(map[string]any{"RESEND_API_KEY": "re_other", "USER_SETUP_WEBHOOKS": false, "YOUTUBE_PRIVACY_ACCEPTED": true}); code != http.StatusOK {
		t.Fatalf("PUT = %d", code)
	}
	env := site.readJSON("env.json")
	assertTursoSettings(t, env, true, "libsql://site-org.turso.io", "turso-token")
	if env["RESEND_API_KEY"] != "re_other" {
		t.Fatal("the unrelated field was not saved")
	}
}

func TestUpdateAdvancedConfigIgnoresGoogleTokens(t *testing.T) {
	env := devLikeEnv()
	env["GOOGLE_ACCESS_TOKEN"] = "access"
	env["GOOGLE_REFRESH_TOKEN"] = "refresh"
	env["GOOGLE_TOKEN_EXPIRY"] = "2026-12-05T00:00:00Z"
	site := newFeaturesTestSite(t, env, devLikeBrand())
	for _, body := range []map[string]any{
		{"GOOGLE_ACCESS_TOKEN": "forged", "GOOGLE_REFRESH_TOKEN": "forged", "GOOGLE_TOKEN_EXPIRY": "2099-01-01T00:00:00Z"},
		{"google_access_token": "forged", "google_refresh_token": "forged", "google_token_expiry": "2099-01-01T00:00:00Z"},
	} {
		if code := site.putAdvanced(body); code != http.StatusOK {
			t.Fatalf("PUT = %d", code)
		}
		stored := site.readJSON("env.json")
		if stored["GOOGLE_ACCESS_TOKEN"] != "access" || stored["GOOGLE_REFRESH_TOKEN"] != "refresh" || stored["GOOGLE_TOKEN_EXPIRY"] != "2026-12-05T00:00:00Z" {
			t.Fatalf("Google tokens changed by %v", body)
		}
	}
}

func TestUpdateAdvancedConfigIgnoresAdminPassword(t *testing.T) {
	hash, err := bcrypt.GenerateFromPassword([]byte("old-password-1"), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	env := devLikeEnv()
	env["ADMIN_PASSWORD_HASH"] = string(hash)
	site := newFeaturesTestSite(t, env, devLikeBrand())
	for _, body := range []map[string]any{{"admin_password": "new-password-1"}, {"ADMIN_PASSWORD": "new-password-1"}} {
		if code := site.putAdvanced(body); code != http.StatusOK {
			t.Fatalf("PUT = %d", code)
		}
		if site.readJSON("env.json")["ADMIN_PASSWORD_HASH"] != string(hash) {
			t.Fatalf("the main admin's hash changed by %v", body)
		}
	}
	var status struct {
		Data map[string]any `json:"data"`
	}
	if err := json.Unmarshal(site.do(http.MethodGet, "/config/advanced", "").Body.Bytes(), &status); err != nil {
		t.Fatal(err)
	}
	if _, ok := status.Data["adminPasswordSet"]; ok {
		t.Fatal("the status still reports adminPasswordSet")
	}
}

func TestUpdateAdvancedConfigRejectsBadShopifyDomain(t *testing.T) {
	site := newFeaturesTestSite(t, devLikeEnv(), devLikeBrand())
	for _, domain := range []string{"http://10.0.0.5", "https://my-shop.myshopify.com", "evil.com", "a.myshopify.com.evil.com", "my_shop.myshopify.com", "-shop.myshopify.com", "my-shop.myshopify.com/x"} {
		if code := site.putAdvanced(map[string]any{"SHOPIFY_STORE_DOMAIN": domain}); code != http.StatusBadRequest {
			t.Errorf("domain %q = %d, want 400", domain, code)
		}
	}
	if _, stored := site.readJSON("env.json")["SHOPIFY_STORE_DOMAIN"]; stored && site.readJSON("env.json")["SHOPIFY_STORE_DOMAIN"] != "" {
		t.Fatal("a refused domain was stored")
	}
	if code := site.putAdvanced(map[string]any{"SHOPIFY_STORE_DOMAIN": "  My-Shop.myshopify.com "}); code != http.StatusOK {
		t.Fatalf("a valid domain = %d", code)
	}
	if got := site.readJSON("env.json")["SHOPIFY_STORE_DOMAIN"]; got != "my-shop.myshopify.com" {
		t.Fatalf("stored domain %q, want my-shop.myshopify.com", got)
	}
}

func TestUpdateAdvancedConfigRejectsBadShopifySlug(t *testing.T) {
	site := newFeaturesTestSite(t, devLikeEnv(), devLikeBrand())
	for _, slug := range []string{"my/shop", "my.shop", "my shop", "-shop", "admin.shopify.com/store/my-shop", "shop?x=1"} {
		if code := site.putAdvanced(map[string]any{"SHOPIFY_ADMIN_SLUG": slug}); code != http.StatusBadRequest {
			t.Errorf("slug %q = %d, want 400", slug, code)
		}
	}
	if code := site.putAdvanced(map[string]any{"SHOPIFY_ADMIN_SLUG": " My-Shop2 "}); code != http.StatusOK {
		t.Fatalf("a valid slug = %d", code)
	}
	if got := site.readJSON("env.json")["SHOPIFY_ADMIN_SLUG"]; got != "my-shop2" {
		t.Fatalf("stored slug %q, want my-shop2", got)
	}
}

// Any admin turns staging mode on and off; env.json and every answer agree each time.
func TestStagingModeSwitch(t *testing.T) {
	site := newFeaturesTestSite(t, devLikeEnv(), devLikeBrand())
	site.principal = nonMainAdmin
	get := func(path string) map[string]any {
		t.Helper()
		var body map[string]any
		if err := json.Unmarshal(site.do(http.MethodGet, path, "").Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		return body
	}
	check := func(when string, on bool) {
		t.Helper()
		stored, _ := site.readJSON("env.json")["STAGING_MODE"].(bool)
		if stored != on {
			t.Errorf("%s: env.json says %t, want %t", when, stored, on)
		}
		for _, path := range []string{"/config/brand", "/config/brand/full"} {
			value, named := get(path)["STAGING_MODE"]
			if named != on || (on && value != true) {
				t.Errorf("%s: %s has STAGING_MODE %v (named %t), want %t", when, path, value, named, on)
			}
		}
		if got := get("/config/advanced")["data"].(map[string]any)["stagingMode"]; got != on {
			t.Errorf("%s: /config/advanced says %v, want %t", when, got, on)
		}
		if _, named := site.readJSON("brand.json")["STAGING_MODE"]; named {
			t.Errorf("%s: brand.json has STAGING_MODE", when)
		}
	}

	check("never set", false)
	if code := site.putAdvanced(map[string]any{"STAGING_MODE": true}); code != http.StatusOK {
		t.Fatalf("turning it on = %d", code)
	}
	check("turned on", true)
	if code := site.putAdvanced(map[string]any{"SHOPIFY_API_VERSION": "2026-01"}); code != http.StatusOK {
		t.Fatalf("saving another field = %d", code)
	}
	check("another field saved", true)
	if code := site.do(http.MethodPut, "/config/brand", `{"SLOGAN":"Hello","STAGING_MODE":false}`).Code; code != http.StatusOK {
		t.Fatalf("saving the brand = %d", code)
	}
	check("brand saved", true)
	if code := site.putAdvanced(map[string]any{"STAGING_MODE": false}); code != http.StatusOK {
		t.Fatalf("turning it off = %d", code)
	}
	check("turned off", false)
	if code := site.do(http.MethodPut, "/config/brand", `{"SLOGAN":"Hi","STAGING_MODE":true}`).Code; code != http.StatusOK {
		t.Fatalf("saving the brand = %d", code)
	}
	check("turned on through the brand", false)
}

// A value typed into brand.json counts for nothing.
func TestStagingModeIgnoresBrandFile(t *testing.T) {
	brand := devLikeBrand()
	brand["STAGING_MODE"] = true
	site := newFeaturesTestSite(t, devLikeEnv(), brand)
	for _, path := range []string{"/config/brand", "/config/brand/full"} {
		if bytes.Contains(site.do(http.MethodGet, path, "").Body.Bytes(), []byte("STAGING_MODE")) {
			t.Errorf("%s took STAGING_MODE from brand.json", path)
		}
	}
}
