package services

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/caching/types"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
	"github.com/AtRiskMedia/tractstack-go/pkg/config"
)

// The live frontend.css is replaced whole through a temp file and a rename, so a
// reader never sees a half-written file and a failed write leaves the old one.
func TestUpdateTailwindCSSWritesAtomically(t *testing.T) {
	prev := config.BackendPath
	config.BackendPath = t.TempDir() + "/"
	t.Cleanup(func() { config.BackendPath = prev })

	const tenantID = "tw-tenant"
	_, base := setupBunnyResourceTest(t)
	tenantCtx := &tenant.Context{
		TenantID: tenantID,
		Config:   &tenant.Config{TenantID: tenantID, BrandConfig: &types.BrandConfig{}},
		Logger:   base.Logger,
	}
	svc := NewTailwindService(nil, NewConfigService(base.Logger), base.Logger)

	cssDir := filepath.Join(tenant.MediaPath(tenantID), "css")
	cssPath := filepath.Join(cssDir, "frontend.css")
	for _, css := range []string{".first{color:red}", ".second{color:blue}"} {
		ver, err := svc.UpdateTailwindCSS(tenantCtx, css)
		if err != nil {
			t.Fatalf("UpdateTailwindCSS: %v", err)
		}
		if ver == 0 || tenantCtx.Config.BrandConfig.StylesVer != ver {
			t.Fatalf("StylesVer not bumped: got %d, config %d", ver, tenantCtx.Config.BrandConfig.StylesVer)
		}
		got, err := os.ReadFile(cssPath)
		if err != nil {
			t.Fatal(err)
		}
		if string(got) != css {
			t.Fatalf("frontend.css = %q, want %q", got, css)
		}
	}

	info, err := os.Stat(cssPath)
	if err != nil {
		t.Fatal(err)
	}
	// 0644 as os.WriteFile creates it (the process umask applies, as before).
	ref := filepath.Join(t.TempDir(), "ref.css")
	if err := os.WriteFile(ref, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	refInfo, err := os.Stat(ref)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != refInfo.Mode().Perm() {
		t.Fatalf("frontend.css mode %v, want %v", info.Mode().Perm(), refInfo.Mode().Perm())
	}
	entries, err := os.ReadDir(cssDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != "frontend.css" {
		names := []string{}
		for _, e := range entries {
			names = append(names, e.Name())
		}
		t.Fatalf("media/css holds %v, want only frontend.css", names)
	}
}
