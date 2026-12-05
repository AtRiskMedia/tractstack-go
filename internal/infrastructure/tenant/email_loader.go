// Package tenant provides tenant-specific infrastructure components.
package tenant

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/utilities"
	pkgconfig "github.com/AtRiskMedia/tractstack-go/pkg/config"
)

const emailManifestFilename = "manifest.json"

// emailManifestEntry is one row in emails/manifest.json (system or tenant).
type emailManifestEntry struct {
	Category   string `json:"category"`
	Name       string `json:"name"`
	AdminTitle string `json:"adminTitle"`
}

type emailManifestDocument struct {
	Templates []emailManifestEntry `json:"templates"`
}

// EmailTemplateListEntry is one template row for GET /emails/templates.
type EmailTemplateListEntry struct {
	Name       string `json:"name"`
	AdminTitle string `json:"adminTitle"`
}

// EmailConfigLoader defines the interface for loading and saving email template configurations,
// abstracting the underlying filesystem or storage layer.
type EmailConfigLoader interface {
	ReadTemplate(tenantID, category, filename string) ([]byte, error)
	WriteTemplate(tenantID, category, filename string, data []byte) error
	ListTemplates(tenantID string) (map[string][]EmailTemplateListEntry, error)
}

// LocalEmailConfigLoader implements EmailConfigLoader using the local filesystem.
type LocalEmailConfigLoader struct{}

// NewLocalEmailConfigLoader creates a new instance of LocalEmailConfigLoader.
func NewLocalEmailConfigLoader() *LocalEmailConfigLoader {
	return &LocalEmailConfigLoader{}
}

// emailTemplateRelPath is category/filename, refused unless both are single path
// segments with no separator or dot-dot.
func emailTemplateRelPath(category, filename string) (string, error) {
	for _, part := range []string{category, filename} {
		if part == "" || part == "." || part == ".." || strings.ContainsAny(part, `/\`) || strings.ContainsRune(part, 0) {
			return "", fmt.Errorf("invalid email template path %q/%q", category, filename)
		}
	}
	return filepath.Join(category, filename), nil
}

// ReadTemplate fetches the requested template, strictly enforcing the fallback hierarchy.
// It checks the tenant's specific configuration directory first, then falls back to the system default.
// Both paths are resolved under their emails directory.
func (l *LocalEmailConfigLoader) ReadTemplate(tenantID, category, filename string) ([]byte, error) {
	rel, err := emailTemplateRelPath(category, filename)
	if err != nil {
		return nil, err
	}

	tenantRoot := filepath.Join(pkgconfig.BackendPath, "config", tenantID, "emails")
	tenantPath, err := utilities.ResolveUnderRoot(tenantRoot, rel)
	if err == nil {
		data, readErr := os.ReadFile(tenantPath)
		if readErr == nil {
			return data, nil
		}
		if !os.IsNotExist(readErr) {
			return nil, fmt.Errorf("failed to read tenant template: %w", readErr)
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("refused tenant template path: %w", err)
	}

	// Fallback to system default
	fallbackPath, err := utilities.ResolveUnderRoot(filepath.Join("pkg", "emails"), rel)
	if err != nil {
		return nil, fmt.Errorf("template not found in tenant or fallback paths: %w", err)
	}
	fallbackData, fallbackErr := os.ReadFile(fallbackPath)
	if fallbackErr != nil {
		return nil, fmt.Errorf("template not found in tenant or fallback paths: %w", fallbackErr)
	}
	return fallbackData, nil
}

// WriteTemplate persists an email template payload to the tenant's specific configuration directory.
func (l *LocalEmailConfigLoader) WriteTemplate(tenantID, category, filename string, data []byte) error {
	rel, err := emailTemplateRelPath(category, filename)
	if err != nil {
		return err
	}

	emailsRoot := filepath.Join(pkgconfig.BackendPath, "config", tenantID, "emails")
	if err := os.MkdirAll(emailsRoot, 0o755); err != nil {
		return fmt.Errorf("failed to create tenant email directory: %w", err)
	}
	filePath, err := utilities.ResolveUnderRoot(emailsRoot, rel)
	if err != nil {
		return fmt.Errorf("refused tenant template path: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(filePath), 0o755); err != nil {
		return fmt.Errorf("failed to create tenant email directory: %w", err)
	}

	if err := os.WriteFile(filePath, data, 0o644); err != nil {
		return fmt.Errorf("failed to write template file: %w", err)
	}

	return nil
}

// ListTemplates loads the system manifest, merges the tenant manifest when present,
// and returns only entries whose template JSON exists (tenant override or pkg fallback).
func (l *LocalEmailConfigLoader) ListTemplates(tenantID string) (map[string][]EmailTemplateListEntry, error) {
	systemPath := filepath.Join("pkg", "emails", emailManifestFilename)
	systemEntries, err := l.readManifestFile(systemPath)
	if err != nil {
		return nil, fmt.Errorf("read system email manifest: %w", err)
	}

	tenantManifestPath := filepath.Join(pkgconfig.BackendPath, "config", tenantID, "emails", emailManifestFilename)
	var tenantEntries []emailManifestEntry
	if data, err := os.ReadFile(tenantManifestPath); err == nil {
		var mf emailManifestDocument
		if err := json.Unmarshal(data, &mf); err != nil {
			return nil, fmt.Errorf("parse tenant email manifest: %w", err)
		}
		tenantEntries = mf.Templates
	} else if !os.IsNotExist(err) {
		return nil, fmt.Errorf("read tenant email manifest: %w", err)
	}

	merged := mergeEmailManifests(systemEntries, tenantEntries)
	merged = l.filterResolvableTemplates(tenantID, merged)

	out := make(map[string][]EmailTemplateListEntry)
	for _, e := range merged {
		if e.Category == "" || e.Name == "" {
			continue
		}
		out[e.Category] = append(out[e.Category], EmailTemplateListEntry{
			Name:       e.Name,
			AdminTitle: e.AdminTitle,
		})
	}
	return out, nil
}

func (l *LocalEmailConfigLoader) readManifestFile(path string) ([]emailManifestEntry, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var mf emailManifestDocument
	if err := json.Unmarshal(data, &mf); err != nil {
		return nil, err
	}
	return mf.Templates, nil
}

type manifestKey struct {
	category string
	name     string
}

func mergeEmailManifests(system, tenant []emailManifestEntry) []emailManifestEntry {
	mergedByKey := make(map[manifestKey]emailManifestEntry)
	for _, e := range system {
		k := manifestKey{e.Category, e.Name}
		mergedByKey[k] = e
	}
	for _, e := range tenant {
		k := manifestKey{e.Category, e.Name}
		mergedByKey[k] = e
	}

	systemKeys := make(map[manifestKey]bool)
	for _, e := range system {
		systemKeys[manifestKey{e.Category, e.Name}] = true
	}

	out := make([]emailManifestEntry, 0, len(mergedByKey))
	for _, e := range system {
		k := manifestKey{e.Category, e.Name}
		out = append(out, mergedByKey[k])
	}
	for _, e := range tenant {
		k := manifestKey{e.Category, e.Name}
		if !systemKeys[k] {
			out = append(out, mergedByKey[k])
		}
	}
	return out
}

func (l *LocalEmailConfigLoader) filterResolvableTemplates(tenantID string, entries []emailManifestEntry) []emailManifestEntry {
	var out []emailManifestEntry
	for _, e := range entries {
		if !utilities.IsValidPathParam(e.Category) || !utilities.IsValidPathParam(e.Name) {
			continue
		}
		filename := fmt.Sprintf("%s.json", e.Name)
		if _, err := l.ReadTemplate(tenantID, e.Category, filename); err == nil {
			out = append(out, e)
		}
	}
	return out
}
