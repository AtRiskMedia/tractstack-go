// Package tenant provides tenant-specific infrastructure components.
package tenant

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"

	pkgconfig "github.com/AtRiskMedia/tractstack-go/pkg/config"
)

const recipeManifestFilename = "manifest.json"

// ErrRecipeNotFound is returned when a recipe exists neither as a tenant file
// nor as a system default.
var ErrRecipeNotFound = errors.New("recipe not found")

// ErrDefaultRecipe is returned when a delete targets a system default that has
// no tenant override.
var ErrDefaultRecipe = errors.New("a default recipe can't be deleted")

// recipeManifestEntry is one row in recipes/manifest.json (system or tenant).
type recipeManifestEntry struct {
	Category   string `json:"category"`
	Name       string `json:"name"`
	AdminTitle string `json:"adminTitle"`
}

type recipeManifestDocument struct {
	Templates []recipeManifestEntry `json:"templates"`
}

// RecipeListEntry is one recipe row for GET /recipes/templates.
type RecipeListEntry struct {
	Name       string `json:"name"`
	AdminTitle string `json:"adminTitle"`
}

// RecipeConfigLoader defines the interface for loading and saving page recipes,
// abstracting the underlying filesystem or storage layer.
type RecipeConfigLoader interface {
	ReadRecipe(tenantID, category, filename string) ([]byte, error)
	WriteRecipe(tenantID, category, filename string, data []byte) error
	ListRecipes(tenantID string) (map[string][]RecipeListEntry, error)
	UpsertManifestEntry(tenantID, category, name, adminTitle string) error
	DeleteRecipe(tenantID, category, name string) error
}

// LocalRecipeConfigLoader implements RecipeConfigLoader using the local filesystem.
type LocalRecipeConfigLoader struct {
	// systemDir holds the system defaults. Like pkg/emails, it is resolved
	// relative to the process's working directory.
	systemDir string
	// manifestMu serializes read-modify-write cycles on tenant manifests.
	manifestMu sync.Mutex
}

// NewLocalRecipeConfigLoader creates a new instance of LocalRecipeConfigLoader.
func NewLocalRecipeConfigLoader() *LocalRecipeConfigLoader {
	return &LocalRecipeConfigLoader{systemDir: filepath.Join("pkg", "recipes")}
}

func (l *LocalRecipeConfigLoader) tenantDir(tenantID string) string {
	return filepath.Join(pkgconfig.BackendPath, "config", tenantID, "recipes")
}

// ReadRecipe fetches the requested recipe, strictly enforcing the fallback hierarchy.
// It checks the tenant's specific configuration directory first, then falls back to the system default.
func (l *LocalRecipeConfigLoader) ReadRecipe(tenantID, category, filename string) ([]byte, error) {
	tenantPath := filepath.Join(l.tenantDir(tenantID), category, filename)
	fallbackPath := filepath.Join(l.systemDir, category, filename)

	data, err := os.ReadFile(tenantPath)
	if err != nil {
		if os.IsNotExist(err) {
			// Fallback to system default
			fallbackData, fallbackErr := os.ReadFile(fallbackPath)
			if fallbackErr != nil {
				if os.IsNotExist(fallbackErr) {
					return nil, ErrRecipeNotFound
				}
				return nil, fmt.Errorf("failed to read default recipe: %w", fallbackErr)
			}
			return fallbackData, nil
		}
		return nil, fmt.Errorf("failed to read tenant recipe: %w", err)
	}

	return data, nil
}

// WriteRecipe persists a recipe payload to the tenant's specific configuration directory.
func (l *LocalRecipeConfigLoader) WriteRecipe(tenantID, category, filename string, data []byte) error {
	dirPath := filepath.Join(l.tenantDir(tenantID), category)
	if err := os.MkdirAll(dirPath, 0o755); err != nil {
		return fmt.Errorf("failed to create tenant recipe directory: %w", err)
	}

	filePath := filepath.Join(dirPath, filename)
	if err := os.WriteFile(filePath, data, 0o644); err != nil {
		return fmt.Errorf("failed to write recipe file: %w", err)
	}

	return nil
}

// ListRecipes loads the system manifest, merges the tenant manifest when present,
// and returns only entries whose recipe JSON exists (tenant file or pkg fallback).
// Unlike the email manifest, a missing system manifest is an empty list: only the
// binary reaches a deployed site, so pkg/recipes may not be there at all.
func (l *LocalRecipeConfigLoader) ListRecipes(tenantID string) (map[string][]RecipeListEntry, error) {
	systemPath := filepath.Join(l.systemDir, recipeManifestFilename)
	systemEntries, err := l.readManifestFile(systemPath)
	if err != nil {
		return nil, fmt.Errorf("read system recipe manifest: %w", err)
	}

	tenantEntries, err := l.readManifestFile(filepath.Join(l.tenantDir(tenantID), recipeManifestFilename))
	if err != nil {
		return nil, fmt.Errorf("read tenant recipe manifest: %w", err)
	}

	merged := mergeRecipeManifests(systemEntries, tenantEntries)
	merged = l.filterResolvableRecipes(tenantID, merged)

	out := make(map[string][]RecipeListEntry)
	for _, e := range merged {
		if e.Category == "" || e.Name == "" {
			continue
		}
		out[e.Category] = append(out[e.Category], RecipeListEntry{
			Name:       e.Name,
			AdminTitle: e.AdminTitle,
		})
	}
	return out, nil
}

// UpsertManifestEntry adds or updates one recipe row in the tenant manifest.
func (l *LocalRecipeConfigLoader) UpsertManifestEntry(tenantID, category, name, adminTitle string) error {
	l.manifestMu.Lock()
	defer l.manifestMu.Unlock()

	manifestPath := filepath.Join(l.tenantDir(tenantID), recipeManifestFilename)
	entries, err := l.readManifestFile(manifestPath)
	if err != nil {
		return fmt.Errorf("read tenant recipe manifest: %w", err)
	}

	found := false
	for i := range entries {
		if entries[i].Category == category && entries[i].Name == name {
			entries[i].AdminTitle = adminTitle
			found = true
			break
		}
	}
	if !found {
		entries = append(entries, recipeManifestEntry{Category: category, Name: name, AdminTitle: adminTitle})
	}

	return l.writeTenantManifest(tenantID, entries)
}

// DeleteRecipe removes a tenant recipe file and its tenant manifest entry.
// A system default has no tenant file to remove: it answers ErrDefaultRecipe.
// Deleting a tenant override of a default leaves the default in place.
func (l *LocalRecipeConfigLoader) DeleteRecipe(tenantID, category, name string) error {
	filename := fmt.Sprintf("%s.json", name)
	tenantPath := filepath.Join(l.tenantDir(tenantID), category, filename)

	if _, err := os.Stat(tenantPath); err != nil {
		if !os.IsNotExist(err) {
			return fmt.Errorf("failed to read tenant recipe: %w", err)
		}
		if _, fallbackErr := os.Stat(filepath.Join(l.systemDir, category, filename)); fallbackErr == nil {
			return ErrDefaultRecipe
		}
		return ErrRecipeNotFound
	}

	if err := os.Remove(tenantPath); err != nil {
		return fmt.Errorf("failed to delete recipe file: %w", err)
	}

	l.manifestMu.Lock()
	defer l.manifestMu.Unlock()

	manifestPath := filepath.Join(l.tenantDir(tenantID), recipeManifestFilename)
	entries, err := l.readManifestFile(manifestPath)
	if err != nil {
		return fmt.Errorf("read tenant recipe manifest: %w", err)
	}

	kept := make([]recipeManifestEntry, 0, len(entries))
	removed := false
	for _, e := range entries {
		if e.Category == category && e.Name == name {
			removed = true
			continue
		}
		kept = append(kept, e)
	}
	if !removed {
		return nil
	}

	return l.writeTenantManifest(tenantID, kept)
}

func (l *LocalRecipeConfigLoader) writeTenantManifest(tenantID string, entries []recipeManifestEntry) error {
	dirPath := l.tenantDir(tenantID)
	if err := os.MkdirAll(dirPath, 0o755); err != nil {
		return fmt.Errorf("failed to create tenant recipe directory: %w", err)
	}

	if entries == nil {
		entries = []recipeManifestEntry{}
	}
	data, err := json.MarshalIndent(recipeManifestDocument{Templates: entries}, "", "  ")
	if err != nil {
		return fmt.Errorf("failed to marshal recipe manifest: %w", err)
	}

	if err := os.WriteFile(filepath.Join(dirPath, recipeManifestFilename), data, 0o644); err != nil {
		return fmt.Errorf("failed to write recipe manifest: %w", err)
	}
	return nil
}

// readManifestFile reads one manifest. A manifest that doesn't exist is empty.
func (l *LocalRecipeConfigLoader) readManifestFile(path string) ([]recipeManifestEntry, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var mf recipeManifestDocument
	if err := json.Unmarshal(data, &mf); err != nil {
		return nil, err
	}
	return mf.Templates, nil
}

type recipeManifestKey struct {
	category string
	name     string
}

func mergeRecipeManifests(system, tenant []recipeManifestEntry) []recipeManifestEntry {
	mergedByKey := make(map[recipeManifestKey]recipeManifestEntry)
	for _, e := range system {
		k := recipeManifestKey{e.Category, e.Name}
		mergedByKey[k] = e
	}
	for _, e := range tenant {
		k := recipeManifestKey{e.Category, e.Name}
		mergedByKey[k] = e
	}

	systemKeys := make(map[recipeManifestKey]bool)
	for _, e := range system {
		systemKeys[recipeManifestKey{e.Category, e.Name}] = true
	}

	out := make([]recipeManifestEntry, 0, len(mergedByKey))
	for _, e := range system {
		k := recipeManifestKey{e.Category, e.Name}
		out = append(out, mergedByKey[k])
	}
	seenTenant := make(map[recipeManifestKey]bool)
	for _, e := range tenant {
		k := recipeManifestKey{e.Category, e.Name}
		if !systemKeys[k] && !seenTenant[k] {
			seenTenant[k] = true
			out = append(out, mergedByKey[k])
		}
	}
	return out
}

func (l *LocalRecipeConfigLoader) filterResolvableRecipes(tenantID string, entries []recipeManifestEntry) []recipeManifestEntry {
	var out []recipeManifestEntry
	for _, e := range entries {
		filename := fmt.Sprintf("%s.json", e.Name)
		if _, err := l.ReadRecipe(tenantID, e.Category, filename); err == nil {
			out = append(out, e)
		}
	}
	return out
}
