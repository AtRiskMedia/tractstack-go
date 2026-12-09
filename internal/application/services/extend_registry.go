package services

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/observability/logging"
	"github.com/AtRiskMedia/tractstack-go/pkg/config"
)

var (
	importFromRe      = regexp.MustCompile(`(?m)^\s*import\s+(?:[\w*{}\s,]+\s+from\s+)?['"]([^'"]+)['"]\s*;?\s*$`)
	clientDirectiveRe = regexp.MustCompile(`client:(?:load|only|idle|visible)`)
)

// ExtendRegistry is the on-disk / in-memory extend.json shape (version 1).
type ExtendRegistry struct {
	Version int                `json:"version"`
	Hooks   []ExtendHookEntry  `json:"hooks"`
	Routes  []ExtendRouteEntry `json:"routes"`
}

// ExtendHookEntry is one discovered or registered hook.
type ExtendHookEntry struct {
	ID     string   `json:"id"`
	Kind   string   `json:"kind"` // astro | astro+jsx
	Blade  *string  `json:"blade"`
	Files  []string `json:"files"`
	Origin string   `json:"origin"`
}

// ExtendRouteEntry is one discovered or registered route.
type ExtendRouteEntry struct {
	Name      string `json:"name"`
	Shell     string `json:"shell"`
	View      string `json:"view,omitempty"`
	Origin    string `json:"origin"`
	ShellMode string `json:"shellMode"`
}

// RegistryJSONPath is GO_BACKEND_PATH/config/<tenantID>/extend.json.
func RegistryJSONPath(tenantID string) string {
	if tenantID == "" {
		tenantID = "default"
	}
	return filepath.Join(config.BackendPath, "config", tenantID, "extend.json")
}

// ExtendRegistryService serves GET /source/registry (discovery + read) and registry writes.
type ExtendRegistryService struct {
	logger  *logging.ChanneledLogger
	usage   *ExtendUsageService
	history *ExtendHistoryService
}

// NewExtendRegistryService creates the registry service.
func NewExtendRegistryService(logger *logging.ChanneledLogger) *ExtendRegistryService {
	return &ExtendRegistryService{logger: logger}
}

// SetHistory attaches design-history snapshots for trunk writes.
func (s *ExtendRegistryService) SetHistory(h *ExtendHistoryService) {
	s.history = h
}

func (s *ExtendRegistryService) sourceRoot() (string, error) {
	root := SourceRoot(config.BackendPath)
	info, err := os.Stat(root)
	if err != nil || !info.IsDir() {
		return "", ErrExtendDisabled
	}
	return root, nil
}

// GetRegistry returns the registry: the hooks are the site's own blades on disk now, the
// routes come from config/<tenant>/extend.json, which is discovered and written when absent.
func (s *ExtendRegistryService) GetRegistry(tenantID string) (*ExtendRegistry, error) {
	root, err := s.sourceRoot()
	if err != nil {
		return nil, err
	}
	reg, _, err := s.loadOrDiscover(root, tenantID)
	return reg, err
}

// RegenerateAll discovers SourceRoot once and overwrites config/<tenant>/extend.json
// for each tenantID. If Extend is disabled (no SourceRoot), returns nil.
func (s *ExtendRegistryService) RegenerateAll(tenantIDs []string) error {
	root, err := s.sourceRoot()
	if err != nil {
		if err == ErrExtendDisabled {
			return nil
		}
		return err
	}
	reg, err := s.discover(root)
	if err != nil {
		return err
	}
	for _, tenantID := range tenantIDs {
		if err := writeExtendJSON(RegistryJSONPath(tenantID), reg); err != nil {
			return err
		}
	}
	return nil
}

func writeExtendJSON(path string, reg *ExtendRegistry) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	b, err := json.MarshalIndent(reg, "", "  ")
	if err != nil {
		return err
	}
	b = append(b, '\n')
	return os.WriteFile(path, b, 0o644)
}

// discoverHooks lists the site's own hooks: a blade directly in src/pages/codehooks that
// is not the package's is a hook, and its file name is the id.
func discoverHooks(root string) ([]ExtendHookEntry, error) {
	hooks := []ExtendHookEntry{}
	dir := filepath.Join(root, "src", "pages", "codehooks")
	entries, err := os.ReadDir(dir)
	if err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	for _, e := range entries {
		id, isBlade := strings.CutSuffix(e.Name(), ".astro")
		if !isBlade || !e.Type().IsRegular() || strings.HasPrefix(id, ".") || IsCoreBladeID(id) {
			continue
		}
		blade := "src/pages/codehooks/" + e.Name()
		files, kind := analyzeBlade(root, filepath.Join(dir, e.Name()))
		hooks = append(hooks, ExtendHookEntry{ID: id, Kind: kind, Blade: &blade, Files: files, Origin: "discovered"})
	}
	return hooks, nil
}

func (s *ExtendRegistryService) discover(root string) (*ExtendRegistry, error) {
	hooks, err := discoverHooks(root)
	if err != nil {
		return nil, err
	}
	reg := &ExtendRegistry{Version: 1, Hooks: hooks, Routes: []ExtendRouteEntry{}}

	// src/pages/<dir>/[param1].astro minus PlatformDirectories
	pagesRoot := filepath.Join(root, "src", "pages")
	entries, err := os.ReadDir(pagesRoot)
	if err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		name := e.Name()
		if IsPlatformDirectory(name) {
			continue
		}
		shellRel := "src/pages/" + name + "/[param1].astro"
		shellAbs := filepath.Join(root, filepath.FromSlash(shellRel))
		b, err := os.ReadFile(shellAbs)
		if err != nil {
			continue
		}
		shellMode := "manual"
		if ShellMatchesGenerated(string(b), name) {
			shellMode = "generated"
		}
		viewRel := RouteViewRelPath(name)
		viewAbs := filepath.Join(root, filepath.FromSlash(viewRel))
		route := ExtendRouteEntry{
			Name:      name,
			Shell:     shellRel,
			Origin:    "discovered",
			ShellMode: shellMode,
		}
		if _, err := os.Stat(viewAbs); err == nil {
			route.View = viewRel
		}
		reg.Routes = append(reg.Routes, route)
	}

	return reg, nil
}

// analyzeBlade computes hooks[].files and kind from first-level local imports under src/custom/.
func analyzeBlade(sourceRoot, bladeAbs string) (files []string, kind string) {
	kind = "astro"
	b, err := os.ReadFile(bladeAbs)
	if err != nil {
		return nil, kind
	}
	content := string(b)
	fm := astroFrontmatter(content)
	var resolved []string
	for _, sm := range importFromRe.FindAllStringSubmatch(fm, -1) {
		spec := sm[1]
		rel, ok := resolveLocalImport(sourceRoot, filepath.Dir(bladeAbs), spec)
		if !ok {
			continue
		}
		if !strings.HasPrefix(rel, "src/custom/") {
			continue
		}
		resolved = append(resolved, rel)
	}
	files = resolved
	checkClient := content
	for _, f := range files {
		fb, err := os.ReadFile(filepath.Join(sourceRoot, filepath.FromSlash(f)))
		if err == nil {
			checkClient += "\n" + string(fb)
		}
	}
	if clientDirectiveRe.MatchString(checkClient) {
		kind = "astro+jsx"
	}
	return files, kind
}

func astroFrontmatter(src string) string {
	if !strings.HasPrefix(strings.TrimSpace(src), "---") {
		return ""
	}
	rest := src
	if i := strings.Index(src, "---"); i >= 0 {
		rest = src[i+3:]
	}
	if j := strings.Index(rest, "---"); j >= 0 {
		return rest[:j]
	}
	return rest
}

func resolveLocalImport(sourceRoot, fromDir, spec string) (rel string, ok bool) {
	var abs string
	switch {
	case strings.HasPrefix(spec, "@/"):
		abs = filepath.Join(sourceRoot, "src", filepath.FromSlash(strings.TrimPrefix(spec, "@/")))
	case strings.HasPrefix(spec, "./") || strings.HasPrefix(spec, "../"):
		abs = filepath.Join(fromDir, filepath.FromSlash(spec))
	default:
		return "", false
	}
	abs = filepath.Clean(abs)
	candidates := []string{abs}
	exts := []string{".astro", ".tsx", ".ts", ".jsx", ".js", ".mjs"}
	if filepath.Ext(abs) == "" {
		for _, e := range exts {
			candidates = append(candidates, abs+e)
		}
	}
	for _, c := range candidates {
		if info, err := os.Stat(c); err == nil && !info.IsDir() {
			rel, err := filepath.Rel(sourceRoot, c)
			if err != nil {
				return "", false
			}
			return filepath.ToSlash(rel), true
		}
	}
	return "", false
}
