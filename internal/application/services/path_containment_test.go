package services

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/security"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
	"github.com/golang-jwt/jwt/v5"
)

// The files behind an image record are only ever under the tenant's media/images
// directory: traversal, other subdirectories, missing prefixes and other tenants'
// paths are refused, and a missing media root yields nothing to delete.
func TestImageFileDiskPathsContained(t *testing.T) {
	config := filepath.Join(t.TempDir(), "config")
	media := filepath.Join(config, "a", "media")
	if err := os.MkdirAll(filepath.Join(media, "images", "2026-12"), 0o755); err != nil {
		t.Fatal(err)
	}
	resolvedMedia, _ := filepath.EvalSymlinks(media)

	srcSet := "/media/images/2026-12/f_1920px.webp 1920w, /media/images/2026-12/f_1080px.webp 1080w, /media/../../b/env.json 600w"
	paths, refused := imageFileDiskPaths(media, "/media/images/2026-12/f_1920px.webp", &srcSet)
	want := []string{
		filepath.Join(resolvedMedia, "images", "2026-12", "f_1920px.webp"),
		filepath.Join(resolvedMedia, "images", "2026-12", "f_1920px.webp"),
		filepath.Join(resolvedMedia, "images", "2026-12", "f_1080px.webp"),
	}
	if len(paths) != len(want) {
		t.Fatalf("paths = %v, want %v", paths, want)
	}
	for i := range want {
		if paths[i] != want[i] {
			t.Errorf("paths[%d] = %s, want %s", i, paths[i], want[i])
		}
	}
	if len(refused) != 1 || refused[0] != "/media/../../b/env.json" {
		t.Errorf("refused = %v", refused)
	}

	for _, src := range []string{
		"/media/images/../../../b/env.json",
		"/media/../env.json",
		"/media/custom/site.js",
		"/media/images2/x.png",
		"images/2026-12/f.webp",
		"/etc/passwd",
		filepath.Join(config, "b", "env.json"),
	} {
		paths, refused := imageFileDiskPaths(media, src, nil)
		if len(paths) != 0 || len(refused) != 1 {
			t.Errorf("src %q: paths %v, refused %v; want it refused", src, paths, refused)
		}
	}

	paths, refused = imageFileDiskPaths(filepath.Join(config, "missing", "media"), "/media/images/x.webp", nil)
	if len(paths) != 0 || len(refused) != 0 {
		t.Errorf("missing root: paths %v, refused %v; want nothing", paths, refused)
	}
}

func TestGenerateJWTRejectsEmptySecret(t *testing.T) {
	service := &AuthService{}
	token, err := service.GenerateJWT(jwt.MapClaims{"type": "admin_auth"}, "")
	if !errors.Is(err, security.ErrEmptyJWTSecret) || token != "" {
		t.Errorf("token %q, err %v; want ErrEmptyJWTSecret and no token", token, err)
	}
	if token, err := service.GenerateJWT(jwt.MapClaims{"type": "admin_auth"}, "a-real-secret"); err != nil || token == "" {
		t.Errorf("real secret: token %q, err %v", token, err)
	}
}

// The inactive-default safe context (no database, empty JWT secret) refuses a token
// signed with the empty key, for both shapes that reach the principal lookup, without
// a panic: the refusal comes from ValidateJWT, before any lookup.
func TestInactiveDefaultRejectsEmptyKeyToken(t *testing.T) {
	inactive := &tenant.Context{
		TenantID: "default",
		Status:   "inactive",
		Config:   &tenant.Config{TenantID: "default", Status: "inactive"},
	}
	service := &AuthService{}
	for name, claims := range map[string]jwt.MapClaims{
		"pre-cutover, no sub": {"type": "admin_auth", "tenantId": "default", "role": "admin"},
		"admin id as sub":     {"type": "admin_auth", "tenantId": "default", "role": "admin", "sub": "01JINVENTEDADMIN0000000000"},
	} {
		claims["exp"] = time.Now().Add(time.Hour).Unix()
		token, err := jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString([]byte(""))
		if err != nil {
			t.Fatal(err)
		}
		func() {
			defer func() {
				if r := recover(); r != nil {
					t.Errorf("%s: panic %v", name, r)
				}
			}()
			if principal, ok := service.ValidateTokenWithRolesPrincipal(token, inactive, []string{"admin", "editor"}); ok || principal != nil {
				t.Errorf("%s: accepted as %+v", name, principal)
			}
		}()
	}
}
