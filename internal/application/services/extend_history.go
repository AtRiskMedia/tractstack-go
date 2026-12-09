package services

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/observability/logging"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/utilities"
	"github.com/AtRiskMedia/tractstack-go/pkg/config"
)

const (
	historySchemaVersion = 1
	historyMetaFile      = "meta.json"
	historyManifestFile  = "MANIFEST.json"
	historyPendingFile   = "restore-pending.json"
	nsCustomCSS          = "media/css/custom.css"
	nsAssetPrefix        = "custom/"
	nsSourcePrefix       = "src/"
)

var (
	ErrHistoryNotFound     = errors.New("history slot or site point not found")
	ErrHistoryInvalidPath  = errors.New("invalid history path")
	ErrHistoryInvalidJob   = errors.New("invalid history job id")
	ErrHistorySealConflict = errors.New("site history point already exists")
	ErrHistoryNoCustomCSS  = errors.New("custom.css service not configured")
)

// FileHistorySlot is one immutable per-file epoch snapshot.
type FileHistorySlot struct {
	JobID      string `json:"jobId"`
	BuiltAt    string `json:"builtAt"`
	CapturedAt string `json:"capturedAt"`
	Existed    bool   `json:"existed"`
	Size       int64  `json:"size"`
	SHA256     string `json:"sha256,omitempty"`
}

// SiteHistoryMeta is a short index row for a sealed site point.
type SiteHistoryMeta struct {
	JobID      string `json:"jobId"`
	SealedAt   string `json:"sealedAt"`
	BuiltAt    string `json:"builtAt,omitempty"`
	FileCount  int    `json:"fileCount"`
	TotalBytes int64  `json:"totalBytes"`
}

// HistoryMeta is config/<tenant>/extend-history/meta.json.
type HistoryMeta struct {
	SchemaVersion int                          `json:"schemaVersion"`
	Files         map[string][]FileHistorySlot `json:"files"`
	Sites         []SiteHistoryMeta            `json:"sites"`
}

// ManifestFileEntry is one file in a sealed site MANIFEST.
type ManifestFileEntry struct {
	Path   string `json:"path"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}

// SiteManifest is site/<jobId>/MANIFEST.json.
type SiteManifest struct {
	SchemaVersion int                 `json:"schemaVersion"`
	JobID         string              `json:"jobId"`
	BuiltAt       string              `json:"builtAt"`
	SealedAt      string              `json:"sealedAt"`
	TenantID      string              `json:"tenantId"`
	Stamp         BuildStamp          `json:"stamp"`
	Files         []ManifestFileEntry `json:"files"`
	FileCount     int                 `json:"fileCount"`
	TotalBytes    int64               `json:"totalBytes"`
}

// SitePointSummary is returned by ListSitePoints. BuiltAt is the build time stored when
// the point was committed.
type SitePointSummary struct {
	JobID      string `json:"jobId"`
	SealedAt   string `json:"sealedAt"`
	FileCount  int    `json:"fileCount"`
	TotalBytes int64  `json:"totalBytes"`
	BuiltAt    string `json:"builtAt,omitempty"`
}

// SiteRestoreResult counts from RestoreSitePoint.
type SiteRestoreResult struct {
	Written []string `json:"written"`
	Deleted []string `json:"deleted"`
}

// ExtendHistoryService manages Extend design history under config/<tenant>/extend-history/.
type ExtendHistoryService struct {
	logger     *logging.ChanneledLogger
	cssService *ExtendCustomCSSService
	mu         sync.Map // tenantID -> *sync.Mutex, guards meta.json
	siteMu     sync.Map // tenantID -> *sync.Mutex, guards site points and a site restore
}

// NewExtendHistoryService creates the history service.
func NewExtendHistoryService(logger *logging.ChanneledLogger) *ExtendHistoryService {
	return &ExtendHistoryService{logger: logger}
}

// SetCustomCSSService attaches the css writer used on restore (STYLES_VER bump).
func (s *ExtendHistoryService) SetCustomCSSService(css *ExtendCustomCSSService) {
	s.cssService = css
}

func (s *ExtendHistoryService) lock(tenantID string) *sync.Mutex {
	v, _ := s.mu.LoadOrStore(tenantID, &sync.Mutex{})
	return v.(*sync.Mutex)
}

// siteLock serialises a tenant's site restore with sealing, committing and aborting
// site points, so a restore never reads a seal that is being pruned and a seal is
// never taken from a half-restored tree. It is taken before the tree locks and before
// the meta mutex.
func (s *ExtendHistoryService) siteLock(tenantID string) *sync.Mutex {
	v, _ := s.siteMu.LoadOrStore(tenantID, &sync.Mutex{})
	return v.(*sync.Mutex)
}

func historyRoot(tenantID string) string {
	if tenantID == "" {
		tenantID = "default"
	}
	return filepath.Join(config.BackendPath, "config", tenantID, "extend-history")
}

// cleanHistoryRel cleans a relative history path. It refuses an empty or absolute path
// and any ".." segment before cleaning, so a path can never collapse into another
// namespace.
func cleanHistoryRel(rel string) (string, error) {
	slash := filepath.ToSlash(rel)
	if slash == "" || strings.HasPrefix(slash, "/") {
		return "", ErrHistoryInvalidPath
	}
	for _, seg := range strings.Split(slash, "/") {
		if seg == ".." {
			return "", ErrHistoryInvalidPath
		}
	}
	cleaned := filepath.ToSlash(filepath.Clean(slash))
	if cleaned == "." {
		return "", ErrHistoryInvalidPath
	}
	return cleaned, nil
}

// HistoryNsSource is the history key of a source file. Source keys are the path under
// SourceRoot and always begin with src/, so they cannot name an asset or custom.css.
func HistoryNsSource(rel string) (string, error) {
	cleaned, err := cleanHistoryRel(rel)
	if err != nil {
		return "", err
	}
	if !strings.HasPrefix(cleaned, nsSourcePrefix) {
		return "", ErrHistoryInvalidPath
	}
	return cleaned, nil
}

// HistoryNsAsset is the history key of an asset: custom/ plus the path under the
// tenant's asset root.
func HistoryNsAsset(rel string) (string, error) {
	cleaned, err := cleanHistoryRel(rel)
	if err != nil {
		return "", err
	}
	return nsAssetPrefix + cleaned, nil
}

func HistoryNsCustomCSS() string {
	return nsCustomCSS
}

func isSafeJobID(jobID string) bool {
	if jobID == "" || strings.Contains(jobID, "/") || strings.Contains(jobID, "..") || strings.Contains(jobID, "\\") {
		return false
	}
	for _, r := range jobID {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			continue
		}
		return false
	}
	return true
}

// stageCopy copies src into a pending file beside dst. Nothing changes at dst until
// the returned file is committed.
func stageCopy(src, dst string) (staged *utilities.AtomicFile, size int64, sum string, err error) {
	in, err := os.Open(src)
	if err != nil {
		return nil, 0, "", err
	}
	defer in.Close()
	staged, err = utilities.CreateAtomic(dst, 0o644)
	if err != nil {
		return nil, 0, "", err
	}
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(staged, h), in)
	if err != nil {
		staged.Abort()
		return nil, 0, "", err
	}
	return staged, n, hex.EncodeToString(h.Sum(nil)), nil
}

// copyFileAtomic copies src over dst through a temp file of its own, so two copies to
// one destination never share bytes and a reader never sees a partial file.
func copyFileAtomic(src, dst string) (size int64, sum string, err error) {
	staged, size, sum, err := stageCopy(src, dst)
	if err != nil {
		return 0, "", err
	}
	if err := staged.Commit(); err != nil {
		return 0, "", err
	}
	return size, sum, nil
}

func hashFile(path string) (size int64, sum string, err error) {
	f, err := os.Open(path)
	if err != nil {
		return 0, "", err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return 0, "", err
	}
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return 0, "", err
	}
	return info.Size(), hex.EncodeToString(h.Sum(nil)), nil
}

func (s *ExtendHistoryService) loadMeta(tenantID string) (*HistoryMeta, error) {
	path := filepath.Join(historyRoot(tenantID), historyMetaFile)
	b, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return &HistoryMeta{
				SchemaVersion: historySchemaVersion,
				Files:         map[string][]FileHistorySlot{},
				Sites:         []SiteHistoryMeta{},
			}, nil
		}
		return nil, err
	}
	var meta HistoryMeta
	if err := json.Unmarshal(b, &meta); err != nil {
		return nil, fmt.Errorf("parse history meta: %w", err)
	}
	if meta.Files == nil {
		meta.Files = map[string][]FileHistorySlot{}
	}
	if meta.Sites == nil {
		meta.Sites = []SiteHistoryMeta{}
	}
	if meta.SchemaVersion == 0 {
		meta.SchemaVersion = historySchemaVersion
	}
	return &meta, nil
}

func (s *ExtendHistoryService) saveMeta(tenantID string, meta *HistoryMeta) error {
	meta.SchemaVersion = historySchemaVersion
	b, err := json.MarshalIndent(meta, "", "  ")
	if err != nil {
		return err
	}
	b = append(b, '\n')
	if err := utilities.WriteFileAtomic(filepath.Join(historyRoot(tenantID), historyMetaFile), b, 0o644); err != nil {
		return err
	}
	if historyMetaSaved != nil {
		historyMetaSaved(tenantID)
	}
	return nil
}

// historyMetaSaved, when set, is called after each meta.json write. Tests count writes
// with it.
var historyMetaSaved func(tenantID string)

// SnapshotItem names one live file to capture: its history key and its path on disk.
type SnapshotItem struct {
	NS  string
	Abs string
}

// SnapshotBeforeWrite captures pre-write bytes for nsPath under the live stamp epoch.
// Idempotent: if a slot for the current stamp already exists, this is a no-op.
func (s *ExtendHistoryService) SnapshotBeforeWrite(tenantID, nsPath, absPath string) error {
	return s.SnapshotBatch(tenantID, []SnapshotItem{{NS: nsPath, Abs: absPath}})
}

// SnapshotBatch captures every item under the live stamp epoch, reading meta.json once
// and writing it once, so a request that changes many files costs one metadata write.
// A path deleted later keeps its slots: they are the only way to undo the delete.
func (s *ExtendHistoryService) SnapshotBatch(tenantID string, items []SnapshotItem) error {
	if len(items) == 0 {
		return nil
	}
	keys := make([]string, len(items))
	for i, item := range items {
		ns, err := cleanHistoryRel(item.NS)
		if err != nil {
			return err
		}
		keys[i] = ns
	}
	mu := s.lock(tenantID)
	mu.Lock()
	defer mu.Unlock()

	stamp := ReadBuildStamp(config.BackendPath)
	meta, err := s.loadMeta(tenantID)
	if err != nil {
		return err
	}
	changed := false
	var firstErr error
	for i, item := range items {
		added, err := s.captureSlot(tenantID, meta, stamp, keys[i], item.Abs)
		if err != nil {
			firstErr = err
			break
		}
		changed = changed || added
	}
	// The slots captured before a failure are recorded, so no slot file is left unlisted.
	if changed {
		if err := s.saveMeta(tenantID, meta); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

// captureSlot adds the current-epoch slot for nsPath to meta, copying the live file when
// it exists, and prunes the oldest slots. It reports whether meta changed. The caller
// holds the tenant mutex and saves meta.
func (s *ExtendHistoryService) captureSlot(tenantID string, meta *HistoryMeta, stamp BuildStamp, nsPath, absPath string) (bool, error) {
	slots := meta.Files[nsPath]
	for _, slot := range slots {
		if slot.JobID == stamp.JobID {
			return false, nil // epoch already captured
		}
	}

	slot := FileHistorySlot{
		JobID:      stamp.JobID,
		BuiltAt:    stamp.BuiltAt,
		CapturedAt: time.Now().UTC().Format(time.RFC3339),
		Existed:    false,
	}
	info, err := os.Stat(absPath)
	if err == nil && !info.IsDir() {
		slot.Existed = true
		dest := filepath.Join(historyRoot(tenantID), "files", stamp.JobID, filepath.FromSlash(nsPath))
		size, sum, copyErr := copyFileAtomic(absPath, dest)
		if copyErr != nil {
			return false, copyErr
		}
		slot.Size = size
		slot.SHA256 = sum
	} else if err != nil && !os.IsNotExist(err) {
		return false, err
	}

	meta.Files[nsPath] = append([]FileHistorySlot{slot}, slots...)
	maxSlots := config.ExtendFileHistorySlots
	if maxSlots < 1 {
		maxSlots = 1
	}
	for len(meta.Files[nsPath]) > maxSlots {
		old := meta.Files[nsPath][len(meta.Files[nsPath])-1]
		meta.Files[nsPath] = meta.Files[nsPath][:len(meta.Files[nsPath])-1]
		if old.Existed {
			_ = os.Remove(filepath.Join(historyRoot(tenantID), "files", old.JobID, filepath.FromSlash(nsPath)))
		}
	}
	return true, nil
}

// ListFileSlots returns newest-first slots for a namespaced path.
func (s *ExtendHistoryService) ListFileSlots(tenantID, nsPath string) ([]FileHistorySlot, error) {
	nsPath, err := cleanHistoryRel(nsPath)
	if err != nil {
		return nil, err
	}
	mu := s.lock(tenantID)
	mu.Lock()
	defer mu.Unlock()
	meta, err := s.loadMeta(tenantID)
	if err != nil {
		return nil, err
	}
	slots := meta.Files[nsPath]
	if slots == nil {
		return []FileHistorySlot{}, nil
	}
	out := make([]FileHistorySlot, len(slots))
	copy(out, slots)
	return out, nil
}

func (s *ExtendHistoryService) findSlot(meta *HistoryMeta, nsPath, jobID string) (FileHistorySlot, bool) {
	for _, slot := range meta.Files[nsPath] {
		if slot.JobID == jobID {
			return slot, true
		}
	}
	return FileHistorySlot{}, false
}

// RestoreFileSlot writes historical bytes live for one namespaced path.
// Source/asset restore is done here; custom.css uses cssService.Put.
// Caller is responsible for RegenerateAll after source restores.
//
// The slot's bytes are taken first (staged beside the live file, or read into memory
// for custom.css), because capturing the current version may prune the very slot being
// restored. If that capture fails, nothing is changed.
func (s *ExtendHistoryService) RestoreFileSlot(tenantCtx *tenant.Context, nsPath, jobID string) error {
	if tenantCtx == nil {
		return fmt.Errorf("tenant context required")
	}
	tenantID := tenantCtx.TenantID
	nsPath, err := cleanHistoryRel(nsPath)
	if err != nil {
		return err
	}
	if !isSafeJobID(jobID) {
		return ErrHistoryInvalidJob
	}
	liveAbs, err := s.resolveLiveAbs(tenantID, nsPath)
	if err != nil {
		return err
	}
	isCSS := nsPath == nsCustomCSS
	if isCSS && s.cssService == nil {
		return ErrHistoryNoCustomCSS
	}
	if !isCSS {
		// custom.css takes its own lock inside Put.
		lock := &sourceTreeMu
		if strings.HasPrefix(nsPath, nsAssetPrefix) {
			lock = assetTreeLock(tenantID)
		}
		lock.RLock()
		defer lock.RUnlock()
	}

	var staged *utilities.AtomicFile
	var cssBytes []byte
	mu := s.lock(tenantID)
	mu.Lock()
	meta, err := s.loadMeta(tenantID)
	var slot FileHistorySlot
	found := false
	if err == nil {
		slot, found = s.findSlot(meta, nsPath, jobID)
		if found && slot.Existed {
			src := filepath.Join(historyRoot(tenantID), "files", jobID, filepath.FromSlash(nsPath))
			if isCSS {
				cssBytes, err = os.ReadFile(src)
			} else {
				staged, _, _, err = stageCopy(src, liveAbs)
			}
		}
	}
	mu.Unlock()
	if err != nil {
		return err
	}
	if !found {
		return ErrHistoryNotFound
	}

	if isCSS {
		// Put captures the current version itself and fails if it cannot.
		_, err := s.cssService.Put(tenantCtx, string(cssBytes))
		return err
	}

	if err := s.SnapshotBeforeWrite(tenantID, nsPath, liveAbs); err != nil {
		if staged != nil {
			staged.Abort()
		}
		return err
	}
	if !slot.Existed {
		if err := os.Remove(liveAbs); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	}
	return staged.Commit()
}

func (s *ExtendHistoryService) resolveLiveAbs(tenantID, nsPath string) (string, error) {
	switch {
	case nsPath == nsCustomCSS:
		return CustomCSSPath(config.BackendPath, tenantID), nil
	case strings.HasPrefix(nsPath, nsAssetPrefix):
		rel := strings.TrimPrefix(nsPath, nsAssetPrefix)
		if err := validateAssetRelPath(rel); err != nil {
			return "", fmt.Errorf("%w: %v", ErrHistoryInvalidPath, err)
		}
		root := AssetRoot(config.BackendPath, tenantID)
		return ResolveUnderRoot(root, rel)
	case strings.HasPrefix(nsPath, nsSourcePrefix):
		if IsDeniedSourcePath(nsPath) {
			return "", ErrHistoryInvalidPath
		}
		if IsCoreCodehookBladePath(nsPath) {
			return "", fmt.Errorf("%w: core blade", ErrHistoryInvalidPath)
		}
		root := SourceRoot(config.BackendPath)
		return ResolveUnderRoot(root, nsPath)
	default:
		return "", ErrHistoryInvalidPath
	}
}

// designFile is one enumerated design-tree entry with live abs path.
type designFile struct {
	NS  string
	Abs string
}

// EnumerateDesignTree lists source + assets + custom.css for seal/restore.
func (s *ExtendHistoryService) EnumerateDesignTree(tenantID string) ([]designFile, error) {
	var out []designFile
	root := SourceRoot(config.BackendPath)
	if info, err := os.Stat(root); err != nil || !info.IsDir() {
		return nil, ErrExtendDisabled
	}

	// src/custom/**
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
			if d.IsDir() {
				return nil
			}
			rel, err := filepath.Rel(root, path)
			if err != nil {
				return err
			}
			relSlash := filepath.ToSlash(rel)
			if IsDeniedSourcePath(relSlash) || relSlash == "src/custom/extend.json" {
				return nil
			}
			ns, err := HistoryNsSource(relSlash)
			if err != nil {
				return err
			}
			out = append(out, designFile{NS: ns, Abs: path})
			return nil
		})
		if err != nil {
			return nil, err
		}
	}

	// codehooks blades minus core
	codehooksDir := filepath.Join(root, "src", "pages", "codehooks")
	if entries, err := os.ReadDir(codehooksDir); err == nil {
		for _, e := range entries {
			if e.IsDir() || e.Type()&os.ModeSymlink != 0 {
				continue
			}
			name := e.Name()
			if !strings.HasSuffix(name, ".astro") {
				continue
			}
			id := strings.TrimSuffix(name, ".astro")
			if IsCoreBladeID(id) {
				continue
			}
			out = append(out, designFile{NS: "src/pages/codehooks/" + name, Abs: filepath.Join(codehooksDir, name)})
		}
	}

	// route shells (discover rule: non-platform dirs with [param1].astro)
	pagesRoot := filepath.Join(root, "src", "pages")
	if entries, err := os.ReadDir(pagesRoot); err == nil {
		for _, e := range entries {
			if !e.IsDir() {
				continue
			}
			name := e.Name()
			if IsPlatformDirectory(name) {
				continue
			}
			rel := "src/pages/" + name + "/[param1].astro"
			abs := filepath.Join(root, filepath.FromSlash(rel))
			if fi, err := os.Stat(abs); err == nil && !fi.IsDir() {
				out = append(out, designFile{NS: rel, Abs: abs})
			}
		}
	}

	// assets
	assetRoot := AssetRoot(config.BackendPath, tenantID)
	probe := probeMarkerName(tenantID)
	if info, err := os.Stat(assetRoot); err == nil && info.IsDir() {
		err = filepath.WalkDir(assetRoot, func(path string, d fs.DirEntry, walkErr error) error {
			if walkErr != nil || d.IsDir() {
				return walkErr
			}
			rel, err := filepath.Rel(assetRoot, path)
			if err != nil {
				return err
			}
			relSlash := filepath.ToSlash(rel)
			if relSlash == probe || strings.HasPrefix(relSlash, probe+"/") {
				return nil
			}
			ns, err := HistoryNsAsset(relSlash)
			if err != nil {
				return err
			}
			out = append(out, designFile{NS: ns, Abs: path})
			return nil
		})
		if err != nil {
			// A partial list would seal a partial tree, which a restore would then
			// take as deletions.
			return nil, err
		}
	}

	cssPath := CustomCSSPath(config.BackendPath, tenantID)
	if fi, err := os.Stat(cssPath); err == nil && !fi.IsDir() {
		out = append(out, designFile{NS: HistoryNsCustomCSS(), Abs: cssPath})
	}

	return out, nil
}

// BeginSitePoint provisionally seals the design tree as site/<jobID>/.
// Does not append to meta.Sites (not restorable until CommitSitePoint).
// Immutable; fails if site/<jobID>/ already present.
func (s *ExtendHistoryService) BeginSitePoint(tenantID, jobID string) error {
	if !isSafeJobID(jobID) {
		return ErrHistoryInvalidJob
	}
	site := s.siteLock(tenantID)
	site.Lock()
	defer site.Unlock()
	mu := s.lock(tenantID)
	mu.Lock()
	defer mu.Unlock()

	finalDir := filepath.Join(historyRoot(tenantID), "site", jobID)
	if _, err := os.Stat(finalDir); err == nil {
		return ErrHistorySealConflict
	} else if !os.IsNotExist(err) {
		return err
	}

	files, err := s.EnumerateDesignTree(tenantID)
	if err != nil {
		return err
	}
	stamp := ReadBuildStamp(config.BackendPath)
	tmpDir := filepath.Join(historyRoot(tenantID), "site", ".tmp-"+jobID)
	_ = os.RemoveAll(tmpDir)
	treeDir := filepath.Join(tmpDir, "tree")
	if err := os.MkdirAll(treeDir, 0o755); err != nil {
		return err
	}

	var entries []ManifestFileEntry
	var total int64
	for _, f := range files {
		dest := filepath.Join(treeDir, filepath.FromSlash(f.NS))
		size, sum, err := copyFileAtomic(f.Abs, dest)
		if err != nil {
			_ = os.RemoveAll(tmpDir)
			return fmt.Errorf("seal copy %s: %w", f.NS, err)
		}
		entries = append(entries, ManifestFileEntry{Path: f.NS, Size: size, SHA256: sum})
		total += size
	}

	sealedAt := time.Now().UTC().Format(time.RFC3339)
	manifest := SiteManifest{
		SchemaVersion: historySchemaVersion,
		JobID:         jobID,
		BuiltAt:       "", // filled by CommitSitePoint; empty while provisional
		SealedAt:      sealedAt,
		TenantID:      tenantID,
		Stamp:         stamp,
		Files:         entries,
		FileCount:     len(entries),
		TotalBytes:    total,
	}
	mb, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		_ = os.RemoveAll(tmpDir)
		return err
	}
	mb = append(mb, '\n')
	if err := utilities.WriteFileAtomic(filepath.Join(tmpDir, historyManifestFile), mb, 0o644); err != nil {
		_ = os.RemoveAll(tmpDir)
		return err
	}
	if d, err := os.Open(tmpDir); err == nil {
		_ = d.Sync()
		_ = d.Close()
	}
	if err := os.MkdirAll(filepath.Dir(finalDir), 0o755); err != nil {
		_ = os.RemoveAll(tmpDir)
		return err
	}
	if err := os.Rename(tmpDir, finalDir); err != nil {
		_ = os.RemoveAll(tmpDir)
		return err
	}
	return nil
}

// CommitSitePoint promotes a provisional site/<jobID>/ into meta.Sites (durable history)
// and stores builtAt, the build's time, in the manifest and in meta.
// Idempotent if already listed. Requires the seal directory to exist.
func (s *ExtendHistoryService) CommitSitePoint(tenantID, jobID, builtAt string) error {
	if !isSafeJobID(jobID) {
		return ErrHistoryInvalidJob
	}
	site := s.siteLock(tenantID)
	site.Lock()
	defer site.Unlock()
	mu := s.lock(tenantID)
	mu.Lock()
	defer mu.Unlock()

	finalDir := filepath.Join(historyRoot(tenantID), "site", jobID)
	manifestPath := filepath.Join(finalDir, historyManifestFile)
	b, err := os.ReadFile(manifestPath)
	if err != nil {
		if os.IsNotExist(err) {
			return ErrHistoryNotFound
		}
		return err
	}
	var manifest SiteManifest
	if err := json.Unmarshal(b, &manifest); err != nil {
		return err
	}

	meta, err := s.loadMeta(tenantID)
	if err != nil {
		return err
	}
	for _, p := range meta.Sites {
		if p.JobID == jobID {
			return nil // already committed
		}
	}

	manifest.BuiltAt = builtAt
	mb, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return err
	}
	if err := utilities.WriteFileAtomic(manifestPath, append(mb, '\n'), 0o644); err != nil {
		return err
	}

	meta.Sites = append([]SiteHistoryMeta{{
		JobID:      jobID,
		SealedAt:   manifest.SealedAt,
		BuiltAt:    builtAt,
		FileCount:  manifest.FileCount,
		TotalBytes: manifest.TotalBytes,
	}}, meta.Sites...)

	maxSites := config.ExtendSiteHistorySlots
	if maxSites < 1 {
		maxSites = 1
	}
	for len(meta.Sites) > maxSites {
		old := meta.Sites[len(meta.Sites)-1]
		meta.Sites = meta.Sites[:len(meta.Sites)-1]
		_ = os.RemoveAll(filepath.Join(historyRoot(tenantID), "site", old.JobID))
	}
	return s.saveMeta(tenantID, meta)
}

// PendingSitePoints lists the provisional seals: site/<jobID>/ folders that meta.Sites
// does not list.
func (s *ExtendHistoryService) PendingSitePoints(tenantID string) ([]string, error) {
	mu := s.lock(tenantID)
	mu.Lock()
	defer mu.Unlock()
	entries, err := os.ReadDir(filepath.Join(historyRoot(tenantID), "site"))
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	meta, err := s.loadMeta(tenantID)
	if err != nil {
		return nil, err
	}
	listed := make(map[string]struct{}, len(meta.Sites))
	for _, p := range meta.Sites {
		listed[p.JobID] = struct{}{}
	}
	var pending []string
	for _, e := range entries {
		if !e.IsDir() || !isSafeJobID(e.Name()) {
			continue
		}
		if _, ok := listed[e.Name()]; !ok {
			pending = append(pending, e.Name())
		}
	}
	return pending, nil
}

// RemoveUnfinishedSeals deletes site/.tmp-<jobID>/ folders. One exists only while
// BeginSitePoint runs, so the caller must exclude a running BeginSitePoint (the rebuild
// service holds its lock); what is found then was left by a crash.
func (s *ExtendHistoryService) RemoveUnfinishedSeals(tenantID string) error {
	mu := s.lock(tenantID)
	mu.Lock()
	defer mu.Unlock()
	siteDir := filepath.Join(historyRoot(tenantID), "site")
	entries, err := os.ReadDir(siteDir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	for _, e := range entries {
		if e.IsDir() && strings.HasPrefix(e.Name(), ".tmp-") {
			if err := os.RemoveAll(filepath.Join(siteDir, e.Name())); err != nil {
				return err
			}
		}
	}
	return nil
}

// AbortSitePoint discards a provisional (or committed) site/<jobID>/ and removes it from meta.Sites.
// Idempotent when the seal is already gone.
func (s *ExtendHistoryService) AbortSitePoint(tenantID, jobID string) error {
	if !isSafeJobID(jobID) {
		return ErrHistoryInvalidJob
	}
	site := s.siteLock(tenantID)
	site.Lock()
	defer site.Unlock()
	mu := s.lock(tenantID)
	mu.Lock()
	defer mu.Unlock()

	_ = os.RemoveAll(filepath.Join(historyRoot(tenantID), "site", jobID))
	_ = os.RemoveAll(filepath.Join(historyRoot(tenantID), "site", ".tmp-"+jobID))

	meta, err := s.loadMeta(tenantID)
	if err != nil {
		return err
	}
	filtered := meta.Sites[:0]
	changed := false
	for _, p := range meta.Sites {
		if p.JobID == jobID {
			changed = true
			continue
		}
		filtered = append(filtered, p)
	}
	if !changed {
		return nil
	}
	meta.Sites = filtered
	return s.saveMeta(tenantID, meta)
}

// ListSitePoints returns newest-first site points from meta.
func (s *ExtendHistoryService) ListSitePoints(tenantID string) ([]SitePointSummary, error) {
	mu := s.lock(tenantID)
	mu.Lock()
	defer mu.Unlock()
	meta, err := s.loadMeta(tenantID)
	if err != nil {
		return nil, err
	}
	out := make([]SitePointSummary, 0, len(meta.Sites))
	for _, p := range meta.Sites {
		out = append(out, SitePointSummary{
			JobID:      p.JobID,
			SealedAt:   p.SealedAt,
			FileCount:  p.FileCount,
			TotalBytes: p.TotalBytes,
			BuiltAt:    p.BuiltAt,
		})
	}
	return out, nil
}

// ReadManifest reads site/<jobID>/MANIFEST.json.
func (s *ExtendHistoryService) ReadManifest(tenantID, jobID string) (*SiteManifest, error) {
	if !isSafeJobID(jobID) {
		return nil, ErrHistoryInvalidJob
	}
	b, err := os.ReadFile(filepath.Join(historyRoot(tenantID), "site", jobID, historyManifestFile))
	if err != nil {
		if os.IsNotExist(err) {
			return nil, ErrHistoryNotFound
		}
		return nil, err
	}
	var m SiteManifest
	if err := json.Unmarshal(b, &m); err != nil {
		return nil, err
	}
	return &m, nil
}

// pendingRestore is restore-pending.json: a site restore that has started writing files
// and has not finished. It is how a restore cut short by a crash is completed at the
// next start.
type pendingRestore struct {
	JobID     string `json:"jobId"`
	StartedAt string `json:"startedAt"`
}

func pendingRestorePath(tenantID string) string {
	return filepath.Join(historyRoot(tenantID), historyPendingFile)
}

// RestoreSitePoint restores a sealed site point onto the live design tree, file by
// file. It writes the files the seal lists and deletes the files the design tree lists
// today that the seal lacks; everything the seal never covered (dot-files, .env files,
// node_modules, symlinks, empty folders, the legacy extend.json) is left alone.
// Caller must RegenerateAll + InvalidateTenant afterwards.
func (s *ExtendHistoryService) RestoreSitePoint(tenantCtx *tenant.Context, jobID string) (*SiteRestoreResult, error) {
	if tenantCtx == nil {
		return nil, fmt.Errorf("tenant context required")
	}
	tenantID := tenantCtx.TenantID
	if !isSafeJobID(jobID) {
		return nil, ErrHistoryInvalidJob
	}
	result, cssChanged, err := s.restoreSiteFiles(tenantID, jobID, true)
	if err != nil {
		return result, err
	}
	if err := s.finishRestore(tenantCtx, cssChanged); err != nil {
		return result, err
	}
	return result, nil
}

// restoreSiteFiles does the file part of a site restore under the site lock and the
// write side of every tree lock. With mark set it records the restore as pending before
// the first write; the marker is removed by finishRestore. Running it again for the
// same point changes nothing more: it is how an interrupted restore is completed.
func (s *ExtendHistoryService) restoreSiteFiles(tenantID, jobID string, mark bool) (*SiteRestoreResult, bool, error) {
	site := s.siteLock(tenantID)
	site.Lock()
	defer site.Unlock()

	// Only committed points (meta.Sites) are restorable.
	mu := s.lock(tenantID)
	mu.Lock()
	meta, err := s.loadMeta(tenantID)
	mu.Unlock()
	if err != nil {
		return nil, false, err
	}
	committed := false
	for _, p := range meta.Sites {
		if p.JobID == jobID {
			committed = true
			break
		}
	}
	if !committed {
		return nil, false, ErrHistoryNotFound
	}
	manifest, err := s.ReadManifest(tenantID, jobID)
	if err != nil {
		return nil, false, err
	}
	treeRoot := filepath.Join(historyRoot(tenantID), "site", jobID, "tree")

	sourceTreeMu.Lock()
	defer sourceTreeMu.Unlock()
	assets := assetTreeLock(tenantID)
	assets.Lock()
	defer assets.Unlock()
	css := customCSSLock(tenantID)
	css.Lock()
	defer css.Unlock()

	live, err := s.EnumerateDesignTree(tenantID)
	if err != nil {
		return nil, false, err
	}
	liveSet := make(map[string]string, len(live))
	for _, f := range live {
		liveSet[f.NS] = f.Abs
	}

	// What will change: files whose bytes differ from the seal, files the seal has
	// and the tree lacks, and files the tree has and the seal lacks.
	type change struct {
		ns     string
		abs    string
		delete bool
	}
	var changes []change
	sealed := make(map[string]struct{}, len(manifest.Files))
	for _, entry := range manifest.Files {
		if IsCoreCodehookBladePath(entry.Path) {
			// The package's file: a point sealed before its id was core still lists it.
			continue
		}
		sealed[entry.Path] = struct{}{}
		abs, ok := liveSet[entry.Path]
		if ok {
			if _, sum, err := hashFile(abs); err == nil && sum == entry.SHA256 {
				continue
			}
		} else {
			abs, err = s.resolveLiveAbs(tenantID, entry.Path)
			if err != nil {
				return nil, false, fmt.Errorf("restore %s: %w", entry.Path, err)
			}
		}
		changes = append(changes, change{ns: entry.Path, abs: abs})
	}
	for _, f := range live {
		if _, ok := sealed[f.NS]; !ok {
			changes = append(changes, change{ns: f.NS, abs: f.Abs, delete: true})
		}
	}

	result := &SiteRestoreResult{Written: []string{}, Deleted: []string{}}
	if len(changes) == 0 {
		return result, false, nil
	}

	// Every version about to be overwritten or deleted is captured first, in one
	// history write; if that fails nothing is changed.
	items := make([]SnapshotItem, len(changes))
	for i, c := range changes {
		items[i] = SnapshotItem{NS: c.ns, Abs: c.abs}
	}
	if err := s.SnapshotBatch(tenantID, items); err != nil {
		return nil, false, err
	}

	if mark {
		pending, err := json.Marshal(pendingRestore{JobID: jobID, StartedAt: time.Now().UTC().Format(time.RFC3339)})
		if err != nil {
			return nil, false, err
		}
		if err := utilities.WriteFileAtomic(pendingRestorePath(tenantID), pending, 0o644); err != nil {
			return nil, false, err
		}
	}

	cssChanged := false
	for _, c := range changes {
		if c.delete {
			if err := os.Remove(c.abs); err != nil && !os.IsNotExist(err) {
				return result, cssChanged, fmt.Errorf("restore %s: %w", c.ns, err)
			}
			removeEmptiedDirs(c.ns, c.abs)
			result.Deleted = append(result.Deleted, c.ns)
			continue
		}
		if _, _, err := copyFileAtomic(filepath.Join(treeRoot, filepath.FromSlash(c.ns)), c.abs); err != nil {
			return result, cssChanged, fmt.Errorf("restore %s: %w", c.ns, err)
		}
		result.Written = append(result.Written, c.ns)
		if c.ns == nsCustomCSS {
			cssChanged = true
		}
	}
	return result, cssChanged, nil
}

// removeEmptiedDirs removes the folders a restore's delete left empty, upwards from the
// deleted file, stopping at the folder that is always there: src/custom, the code-hook
// folder, src/pages, the asset root. Each folder held the deleted file, so none was
// empty before.
func removeEmptiedDirs(ns, abs string) {
	var keep int // leading path segments of ns that are never removed
	switch {
	case strings.HasPrefix(ns, "src/pages/codehooks/"):
		keep = 3
	case strings.HasPrefix(ns, "src/custom/"), strings.HasPrefix(ns, "src/pages/"):
		keep = 2
	case strings.HasPrefix(ns, nsAssetPrefix):
		keep = 1
	default:
		return
	}
	depth := len(strings.Split(ns, "/")) - 1 // folders above the file
	dir := filepath.Dir(abs)
	for ; depth > keep; depth-- {
		if os.Remove(dir) != nil { // not empty, or already gone
			return
		}
		dir = filepath.Dir(dir)
	}
}

// finishRestore bumps STYLES_VER when custom.css was rewritten, then clears the pending
// marker. It runs with no tree lock held: the bump updates the tenant's config.
func (s *ExtendHistoryService) finishRestore(tenantCtx *tenant.Context, cssChanged bool) error {
	if cssChanged {
		if s.cssService == nil {
			return ErrHistoryNoCustomCSS
		}
		if _, err := s.cssService.BumpStylesVer(tenantCtx); err != nil {
			return err
		}
	}
	if err := os.Remove(pendingRestorePath(tenantCtx.TenantID)); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

// RecoverPendingRestore completes the file part of a site restore that a crash cut
// short. It reports whether one was pending; the caller then calls
// FinishPendingRestore once the tenant's context can be built. Startup runs it before
// the registry is regenerated from source.
func (s *ExtendHistoryService) RecoverPendingRestore(tenantID string) (bool, error) {
	b, err := os.ReadFile(pendingRestorePath(tenantID))
	if err != nil {
		if os.IsNotExist(err) {
			return false, nil
		}
		return false, err
	}
	var pending pendingRestore
	if err := json.Unmarshal(b, &pending); err != nil {
		return false, fmt.Errorf("parse %s: %w", historyPendingFile, err)
	}
	if !isSafeJobID(pending.JobID) {
		return false, ErrHistoryInvalidJob
	}
	if _, _, err := s.restoreSiteFiles(tenantID, pending.JobID, false); err != nil {
		return true, err
	}
	return true, nil
}

// FinishPendingRestore ends a recovered restore: custom.css may have been rewritten
// before the crash, so STYLES_VER is bumped, and the marker is cleared.
func (s *ExtendHistoryService) FinishPendingRestore(tenantCtx *tenant.Context) error {
	if tenantCtx == nil {
		return fmt.Errorf("tenant context required")
	}
	return s.finishRestore(tenantCtx, s.cssService != nil)
}

// CurrentStamp returns the live build stamp for API responses.
func (s *ExtendHistoryService) CurrentStamp() BuildStamp {
	return ReadBuildStamp(config.BackendPath)
}
