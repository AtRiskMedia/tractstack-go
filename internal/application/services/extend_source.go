package services

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/observability/logging"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/utilities"
	"github.com/AtRiskMedia/tractstack-go/pkg/config"
)

const (
	sourceMaxFileBytes   = 2 << 20 // 2 MiB
	sourceMaxTreeEntries = 20000
)

var (
	ErrSourceNotFound     = errors.New("source file not found")
	ErrSourceTooLarge     = errors.New("source file too large")
	ErrSourceRequired     = errors.New("the site needs this file")
	ErrSourceExists       = errors.New("file already exists")
	ErrSourceInvalidPath  = errors.New("invalid source path")
	ErrSourceForbidden    = errors.New("source path forbidden")
	ErrSourceNotText      = errors.New("not a text source file")
	ErrSourceTreeTooLarge = errors.New("source tree exceeds limit")
	ErrExtendDisabled     = errors.New("extend source root not available")
)

// SourceNode is one entry in GET /extend/source/tree.
type SourceNode struct {
	Name     string `json:"name"`
	Path     string `json:"path"`
	Size     int64  `json:"size"`
	Mtime    string `json:"mtime"`
	IsDir    bool   `json:"isDir"`
	TooLarge bool   `json:"tooLarge,omitempty"`
}

// ExtendSourceService serves allowlisted source under SourceRoot.
type ExtendSourceService struct {
	logger  *logging.ChanneledLogger
	history *ExtendHistoryService
}

// NewExtendSourceService creates the source file service.
func NewExtendSourceService(logger *logging.ChanneledLogger) *ExtendSourceService {
	return &ExtendSourceService{logger: logger}
}

// SetHistory attaches design-history snapshots for writes.
func (s *ExtendSourceService) SetHistory(h *ExtendHistoryService) {
	s.history = h
}

func (s *ExtendSourceService) sourceRoot() (string, error) {
	root := SourceRoot(config.BackendPath)
	info, err := os.Stat(root)
	if err != nil || !info.IsDir() {
		return "", ErrExtendDisabled
	}
	return root, nil
}

func (s *ExtendSourceService) loadRouteNames(tenantID string) map[string]struct{} {
	names := make(map[string]struct{})
	b, err := os.ReadFile(RegistryJSONPath(tenantID))
	if err != nil {
		return names
	}
	var reg struct {
		Routes []struct {
			Name string `json:"name"`
		} `json:"routes"`
	}
	if json.Unmarshal(b, &reg) != nil {
		return names
	}
	for _, r := range reg.Routes {
		if r.Name != "" {
			names[r.Name] = struct{}{}
		}
	}
	return names
}

// Tree walks the invariant-2 / §5 Source tree allowlist. Ephemeral — never writes extend.json.
func (s *ExtendSourceService) Tree(tenantID string) ([]SourceNode, error) {
	root, err := s.sourceRoot()
	if err != nil {
		return nil, err
	}
	routeNames := s.loadRouteNames(tenantID)
	var nodes []SourceNode
	seen := make(map[string]struct{})

	addNode := func(rel string, info os.FileInfo, isDir bool) error {
		rel = filepath.ToSlash(rel)
		if _, ok := seen[rel]; ok {
			return nil
		}
		seen[rel] = struct{}{}
		n := SourceNode{
			Name:  filepath.Base(rel),
			Path:  rel,
			Size:  info.Size(),
			Mtime: info.ModTime().UTC().Format(time.RFC3339),
			IsDir: isDir,
		}
		if !isDir && info.Size() > sourceMaxFileBytes {
			n.TooLarge = true
		}
		nodes = append(nodes, n)
		if len(nodes) > sourceMaxTreeEntries {
			return ErrSourceTreeTooLarge
		}
		return nil
	}

	// Ensure parent dirs appear when listing files.
	ensureParents := func(rel string) error {
		parts := strings.Split(filepath.ToSlash(rel), "/")
		for i := 1; i < len(parts); i++ {
			dirRel := strings.Join(parts[:i], "/")
			if _, ok := seen[dirRel]; ok {
				continue
			}
			abs := filepath.Join(root, filepath.FromSlash(dirRel))
			info, err := os.Stat(abs)
			if err != nil {
				continue
			}
			if err := addNode(dirRel, info, true); err != nil {
				return err
			}
		}
		return nil
	}

	// 1) Walk src/custom/**
	customRoot := filepath.Join(root, "src", "custom")
	if info, err := os.Stat(customRoot); err == nil && info.IsDir() {
		err = filepath.WalkDir(customRoot, func(path string, d fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			name := d.Name()
			if strings.HasPrefix(name, ".") {
				if d.IsDir() {
					return fs.SkipDir
				}
				return nil
			}
			if name == "node_modules" && d.IsDir() {
				return fs.SkipDir
			}
			if d.Type()&os.ModeSymlink != 0 {
				if d.IsDir() {
					return fs.SkipDir
				}
				return nil
			}
			rel, err := filepath.Rel(root, path)
			if err != nil {
				return err
			}
			relSlash := filepath.ToSlash(rel)
			if IsDeniedSourcePath(relSlash) {
				if d.IsDir() {
					return fs.SkipDir
				}
				return nil
			}
			if relSlash == "src/custom/extend.json" {
				return nil
			}
			fi, err := d.Info()
			if err != nil {
				return err
			}
			if err := ensureParents(relSlash); err != nil {
				return err
			}
			return addNode(relSlash, fi, d.IsDir())
		})
		if err != nil {
			return nil, err
		}
	}

	// 2) src/pages/codehooks/*.astro minus core ids
	codehooksDir := filepath.Join(root, "src", "pages", "codehooks")
	if entries, err := os.ReadDir(codehooksDir); err == nil {
		_ = ensureParents("src/pages/codehooks")
		if info, err := os.Stat(codehooksDir); err == nil {
			_ = addNode("src/pages/codehooks", info, true)
		}
		for _, e := range entries {
			if e.IsDir() || e.Type()&os.ModeSymlink != 0 {
				continue
			}
			name := e.Name()
			if strings.HasPrefix(name, ".") || !strings.HasSuffix(name, ".astro") {
				continue
			}
			id := strings.TrimSuffix(name, ".astro")
			if IsCoreBladeID(id) {
				continue
			}
			rel := "src/pages/codehooks/" + name
			fi, err := e.Info()
			if err != nil {
				continue
			}
			if err := addNode(rel, fi, false); err != nil {
				return nil, err
			}
		}
	}

	// 3) src/pages/<name>/[param1].astro for extend.json routes
	for name := range routeNames {
		if IsPlatformDirectory(name) {
			continue
		}
		rel := "src/pages/" + name + "/[param1].astro"
		abs := filepath.Join(root, filepath.FromSlash(rel))
		fi, err := os.Stat(abs)
		if err != nil || fi.IsDir() {
			continue
		}
		if err := ensureParents(rel); err != nil {
			return nil, err
		}
		if err := addNode(rel, fi, false); err != nil {
			return nil, err
		}
	}

	return nodes, nil
}

// GetFile returns text content for an allowlisted source file.
func (s *ExtendSourceService) GetFile(tenantID, rel string) (string, error) {
	root, err := s.sourceRoot()
	if err != nil {
		return "", err
	}
	routeNames := s.loadRouteNames(tenantID)
	abs, err := GuardAllowlistedSourcePath(root, rel, routeNames)
	if err != nil {
		return "", fmt.Errorf("%w: %v", ErrSourceInvalidPath, err)
	}
	info, err := os.Stat(abs)
	if err != nil {
		if os.IsNotExist(err) {
			return "", ErrSourceNotFound
		}
		return "", err
	}
	if info.IsDir() {
		return "", ErrSourceNotFound
	}
	if info.Size() > sourceMaxFileBytes {
		return "", ErrSourceTooLarge
	}
	b, err := os.ReadFile(abs)
	if err != nil {
		return "", err
	}
	if !utf8.Valid(b) {
		return "", ErrSourceNotText
	}
	return string(b), nil
}

// PutFile writes text to an allowlisted source file. Refuses core blades.
func (s *ExtendSourceService) PutFile(tenantID, rel, content string) error {
	sourceTreeMu.RLock()
	defer sourceTreeMu.RUnlock()
	root, err := s.sourceRoot()
	if err != nil {
		return err
	}
	if IsCoreCodehookBladePath(rel) {
		return fmt.Errorf("%w: core blade", ErrSourceForbidden)
	}
	routeNames := s.loadRouteNames(tenantID)
	abs, err := GuardAllowlistedSourcePath(root, rel, routeNames)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrSourceInvalidPath, err)
	}
	info, err := os.Stat(abs)
	if err != nil {
		if os.IsNotExist(err) {
			// Allow write only if parent exists and path is allowlisted (create missing free-text files under custom).
			if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
				return err
			}
		} else {
			return err
		}
	} else if info.IsDir() {
		return ErrSourceNotFound
	}
	if err := snapshotSourceFile(s.history, tenantID, rel, abs); err != nil {
		return err
	}
	return utilities.WriteFileAtomic(abs, []byte(content), 0o644)
}

// CreateFile makes a new, empty source file. An existing path is refused and left as it is.
func (s *ExtendSourceService) CreateFile(tenantID, rel string) error {
	sourceTreeMu.RLock()
	defer sourceTreeMu.RUnlock()
	root, err := s.sourceRoot()
	if err != nil {
		return err
	}
	if IsCoreCodehookBladePath(rel) {
		return fmt.Errorf("%w: core blade", ErrSourceForbidden)
	}
	abs, err := GuardAllowlistedSourcePath(root, rel, s.loadRouteNames(tenantID))
	if err != nil {
		return fmt.Errorf("%w: %v", ErrSourceInvalidPath, err)
	}
	if _, err := os.Stat(abs); err == nil {
		return fmt.Errorf("%w: %s", ErrSourceExists, rel)
	} else if !os.IsNotExist(err) {
		return err
	}
	if err := snapshotSourceFile(s.history, tenantID, rel, abs); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
		return err
	}
	// O_EXCL, not WriteFileAtomic, whose rename would replace a file made meanwhile.
	f, err := os.OpenFile(abs, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if os.IsExist(err) {
		return fmt.Errorf("%w: %s", ErrSourceExists, rel)
	}
	if err != nil {
		return err
	}
	return f.Close()
}

// requiredSourceFiles are the site's own files that the package imports: they can be
// edited, not deleted.
var requiredSourceFiles = map[string]struct{}{
	"src/custom/HeaderWidget.astro": {},
	"src/custom/customHelpers.ts":   {},
}

// DeleteFile removes one of the site's own files under src/custom. Its content is kept in
// the file history, which a new file of the same name shows again. Hook and route blades
// are removed as hooks and routes, which check what uses them.
func (s *ExtendSourceService) DeleteFile(tenantID, rel string) error {
	sourceTreeMu.RLock()
	defer sourceTreeMu.RUnlock()
	root, err := s.sourceRoot()
	if err != nil {
		return err
	}
	ns, err := HistoryNsSource(rel)
	if err != nil || !strings.HasPrefix(ns, "src/custom/") || !IsAllowlistedSourcePath(ns, nil) {
		return fmt.Errorf("%w: only files under src/custom can be deleted here", ErrSourceInvalidPath)
	}
	if _, needed := requiredSourceFiles[ns]; needed {
		return fmt.Errorf("%w: %s", ErrSourceRequired, ns)
	}
	abs, err := ResolveUnderRoot(root, ns)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrSourceInvalidPath, err)
	}
	if info, err := os.Stat(abs); os.IsNotExist(err) || (err == nil && info.IsDir()) {
		return ErrSourceNotFound
	} else if err != nil {
		return err
	}
	if err := snapshotSourceFile(s.history, tenantID, ns, abs); err != nil {
		return err
	}
	if err := os.Remove(abs); err != nil {
		return err
	}
	removeEmptiedDirs(ns, abs)
	return nil
}

// snapshotSourceFile captures a source file's current version before it is written or
// removed. A capture that fails is returned, so the caller changes nothing: history
// never silently skips a version.
func snapshotSourceFile(h *ExtendHistoryService, tenantID, rel, abs string) error {
	if h == nil {
		return nil
	}
	ns, err := HistoryNsSource(rel)
	if err != nil {
		return err
	}
	return h.SnapshotBeforeWrite(tenantID, ns, abs)
}
