package tenant

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	pkgconfig "github.com/AtRiskMedia/tractstack-go/pkg/config"
)

const recipeTestTenant = "test-tenant"

// newRecipeTestLoader points the loader at a temp backend and a temp system
// directory. withSystem seeds one system default, "bunny-video/seed".
func newRecipeTestLoader(t *testing.T, withSystem bool) (*LocalRecipeConfigLoader, string) {
	t.Helper()

	previous := pkgconfig.BackendPath
	pkgconfig.BackendPath = t.TempDir()
	t.Cleanup(func() { pkgconfig.BackendPath = previous })

	systemDir := filepath.Join(t.TempDir(), "recipes")
	if withSystem {
		if err := os.MkdirAll(filepath.Join(systemDir, "bunny-video"), 0o755); err != nil {
			t.Fatal(err)
		}
		writeTestFile(t, filepath.Join(systemDir, "manifest.json"), `{"templates":[{"category":"bunny-video","name":"seed","adminTitle":"Seed"}]}`)
		writeTestFile(t, filepath.Join(systemDir, "bunny-video", "seed.json"), `{"id":"seed","title":"Seed"}`)
	}

	loader := NewLocalRecipeConfigLoader()
	loader.systemDir = systemDir
	return loader, filepath.Join(pkgconfig.BackendPath, "config", recipeTestTenant, "recipes")
}

func writeTestFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestRecipeLoaderListsNothingWithoutSystemDir(t *testing.T) {
	loader, _ := newRecipeTestLoader(t, false)

	list, err := loader.ListRecipes(recipeTestTenant)
	if err != nil {
		t.Fatalf("a missing pkg/recipes must be an empty list, got error: %v", err)
	}
	if len(list) != 0 {
		t.Fatalf("expected no recipes, got %v", list)
	}

	// Tenant recipes still work with no system directory at all.
	if err := loader.WriteRecipe(recipeTestTenant, "bunny-video", "mine.json", []byte(`{"id":"mine"}`)); err != nil {
		t.Fatal(err)
	}
	if err := loader.UpsertManifestEntry(recipeTestTenant, "bunny-video", "mine", "Mine"); err != nil {
		t.Fatal(err)
	}
	list, err = loader.ListRecipes(recipeTestTenant)
	if err != nil {
		t.Fatal(err)
	}
	if got := list["bunny-video"]; len(got) != 1 || got[0].Name != "mine" || got[0].AdminTitle != "Mine" {
		t.Fatalf("unexpected list: %v", list)
	}
}

func TestRecipeLoaderFallbackOverrideAndRestore(t *testing.T) {
	loader, tenantDir := newRecipeTestLoader(t, true)

	list, err := loader.ListRecipes(recipeTestTenant)
	if err != nil {
		t.Fatal(err)
	}
	if got := list["bunny-video"]; len(got) != 1 || got[0].Name != "seed" {
		t.Fatalf("the system default should be listed through the fallback: %v", list)
	}

	data, err := loader.ReadRecipe(recipeTestTenant, "bunny-video", "seed.json")
	if err != nil || string(data) != `{"id":"seed","title":"Seed"}` {
		t.Fatalf("fallback read failed: %q %v", data, err)
	}

	// A default with no tenant override can't be deleted.
	if err := loader.DeleteRecipe(recipeTestTenant, "bunny-video", "seed"); !errors.Is(err, ErrDefaultRecipe) {
		t.Fatalf("expected ErrDefaultRecipe, got %v", err)
	}

	// Override it, with a new title.
	if err := loader.WriteRecipe(recipeTestTenant, "bunny-video", "seed.json", []byte(`{"id":"seed","title":"Mine"}`)); err != nil {
		t.Fatal(err)
	}
	if err := loader.UpsertManifestEntry(recipeTestTenant, "bunny-video", "seed", "Mine"); err != nil {
		t.Fatal(err)
	}
	// Saving twice keeps one manifest row.
	if err := loader.UpsertManifestEntry(recipeTestTenant, "bunny-video", "seed", "Mine"); err != nil {
		t.Fatal(err)
	}
	list, _ = loader.ListRecipes(recipeTestTenant)
	if got := list["bunny-video"]; len(got) != 1 || got[0].AdminTitle != "Mine" {
		t.Fatalf("the tenant title should win, once: %v", list)
	}
	data, _ = loader.ReadRecipe(recipeTestTenant, "bunny-video", "seed.json")
	if string(data) != `{"id":"seed","title":"Mine"}` {
		t.Fatalf("the tenant file should win: %q", data)
	}

	// Deleting the override restores the default.
	if err := loader.DeleteRecipe(recipeTestTenant, "bunny-video", "seed"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(tenantDir, "bunny-video", "seed.json")); !os.IsNotExist(err) {
		t.Fatalf("the tenant file should be gone: %v", err)
	}
	list, _ = loader.ListRecipes(recipeTestTenant)
	if got := list["bunny-video"]; len(got) != 1 || got[0].AdminTitle != "Seed" {
		t.Fatalf("the default should be back: %v", list)
	}
	data, _ = loader.ReadRecipe(recipeTestTenant, "bunny-video", "seed.json")
	if string(data) != `{"id":"seed","title":"Seed"}` {
		t.Fatalf("the default should be read again: %q", data)
	}
}

func TestRecipeLoaderDeleteTenantRecipe(t *testing.T) {
	loader, _ := newRecipeTestLoader(t, true)

	if err := loader.DeleteRecipe(recipeTestTenant, "bunny-video", "nope"); !errors.Is(err, ErrRecipeNotFound) {
		t.Fatalf("expected ErrRecipeNotFound, got %v", err)
	}
	if _, err := loader.ReadRecipe(recipeTestTenant, "bunny-video", "nope.json"); !errors.Is(err, ErrRecipeNotFound) {
		t.Fatalf("expected ErrRecipeNotFound, got %v", err)
	}

	for _, name := range []string{"one", "two"} {
		if err := loader.WriteRecipe(recipeTestTenant, "bunny-video", name+".json", []byte(`{}`)); err != nil {
			t.Fatal(err)
		}
		if err := loader.UpsertManifestEntry(recipeTestTenant, "bunny-video", name, name); err != nil {
			t.Fatal(err)
		}
	}
	if err := loader.DeleteRecipe(recipeTestTenant, "bunny-video", "one"); err != nil {
		t.Fatal(err)
	}

	list, err := loader.ListRecipes(recipeTestTenant)
	if err != nil {
		t.Fatal(err)
	}
	got := list["bunny-video"]
	if len(got) != 2 || got[0].Name != "seed" || got[1].Name != "two" {
		t.Fatalf("expected seed and two, got %v", got)
	}
}
