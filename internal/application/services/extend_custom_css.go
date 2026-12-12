package services

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"
	"unicode/utf8"

	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/observability/logging"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/utilities"
	"github.com/AtRiskMedia/tractstack-go/pkg/config"
)

const customCSSMaxBytes = 2 << 20 // 2 MiB

var (
	ErrCustomCSSNotFound = errors.New("custom.css not found")
	ErrCustomCSSTooLarge = errors.New("custom.css too large")
	ErrCustomCSSNotText  = errors.New("custom.css is not valid UTF-8")
	// ErrCustomCSSConflict marks a save whose base hash no longer matches the file:
	// something else (a brand-colour save, another editor) changed it since it was read.
	ErrCustomCSSConflict = errors.New("custom.css has changed since it was opened")
)

// CustomCSSHash is the version tag the Extend editor sends back with a save: the hex
// SHA-256 of the file's bytes.
func CustomCSSHash(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// CustomCSSPublicPath is the URL Layout links for an initialized tenant.
const CustomCSSPublicPath = "/media/css/custom.css"

// CustomCSSPath is GO_BACKEND_PATH/config/<tenant>/media/css/custom.css.
func CustomCSSPath(backendPath, tenantID string) string {
	if tenantID == "" {
		tenantID = "default"
	}
	return filepath.Join(backendPath, "config", tenantID, "media", "css", "custom.css")
}

// ExtendCustomCSSService reads and writes the tenant custom.css.
type ExtendCustomCSSService struct {
	configService *ConfigService
	logger        *logging.ChanneledLogger
	history       *ExtendHistoryService
}

// NewExtendCustomCSSService creates the custom.css service.
func NewExtendCustomCSSService(
	configService *ConfigService,
	logger *logging.ChanneledLogger,
) *ExtendCustomCSSService {
	return &ExtendCustomCSSService{
		configService: configService,
		logger:        logger,
	}
}

// SetHistory attaches design-history snapshots for writes.
func (s *ExtendCustomCSSService) SetHistory(h *ExtendHistoryService) {
	s.history = h
}

// Get returns custom.css content, mtime (RFC3339) and hash (CustomCSSHash).
func (s *ExtendCustomCSSService) Get(tenantID string) (string, string, string, error) {
	path := CustomCSSPath(config.BackendPath, tenantID)
	info, err := os.Stat(path)
	if err != nil {
		if os.IsNotExist(err) {
			return "", "", "", ErrCustomCSSNotFound
		}
		return "", "", "", err
	}
	if info.IsDir() {
		return "", "", "", ErrCustomCSSNotFound
	}
	if info.Size() > customCSSMaxBytes {
		return "", "", "", ErrCustomCSSTooLarge
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return "", "", "", err
	}
	if !utf8.Valid(b) {
		return "", "", "", ErrCustomCSSNotText
	}
	return string(b), info.ModTime().UTC().Format(time.RFC3339), CustomCSSHash(b), nil
}

// Put writes custom.css atomically and bumps STYLES_VER so stylesheet URLs change. It
// overwrites the file whatever it holds; a history restore uses it.
func (s *ExtendCustomCSSService) Put(tenantCtx *tenant.Context, content string) (int64, error) {
	ver, _, err := s.PutIfMatch(tenantCtx, content, "")
	return ver, err
}

// PutIfMatch is Put that refuses with ErrCustomCSSConflict when baseHash is set and is
// not the hash of the file on disk, so a save from an editor buffer that predates
// another change (a brand-colour save, another admin's save) cannot silently undo it.
// An empty baseHash skips the check, for clients that do not send one. It returns the
// new STYLES_VER and the hash of the content written.
func (s *ExtendCustomCSSService) PutIfMatch(tenantCtx *tenant.Context, content, baseHash string) (int64, string, error) {
	if tenantCtx == nil || tenantCtx.Config == nil || tenantCtx.Config.BrandConfig == nil {
		return 0, "", fmt.Errorf("brand configuration not loaded")
	}
	if len(content) > customCSSMaxBytes {
		return 0, "", ErrCustomCSSTooLarge
	}
	if !utf8.ValidString(content) {
		return 0, "", ErrCustomCSSNotText
	}

	if err := s.writeFile(tenantCtx.TenantID, content, baseHash); err != nil {
		return 0, "", err
	}
	ver, err := s.BumpStylesVer(tenantCtx)
	if err != nil {
		return 0, "", err
	}
	return ver, CustomCSSHash([]byte(content)), nil
}

// writeFile checks baseHash (when set), captures the current custom.css and replaces
// it, under the file's lock and write mutex. Both are released before the version bump,
// which updates the tenant's config.
func (s *ExtendCustomCSSService) writeFile(tenantID, content, baseHash string) error {
	lock := customCSSLock(tenantID)
	lock.RLock()
	defer lock.RUnlock()
	mu := customCSSWriteMu(tenantID)
	mu.Lock()
	defer mu.Unlock()

	path := CustomCSSPath(config.BackendPath, tenantID)
	if baseHash != "" {
		// A missing file cannot match: the hash came from reading it.
		current, err := os.ReadFile(path)
		if err != nil && !os.IsNotExist(err) {
			return fmt.Errorf("read custom.css: %w", err)
		}
		if err != nil || CustomCSSHash(current) != baseHash {
			return ErrCustomCSSConflict
		}
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("create css directory: %w", err)
	}
	if s.history != nil {
		if err := s.history.SnapshotBeforeWrite(tenantID, HistoryNsCustomCSS(), path); err != nil {
			return err
		}
	}
	if err := utilities.WriteFileAtomic(path, []byte(content), 0o644); err != nil {
		return fmt.Errorf("write custom.css: %w", err)
	}
	return nil
}

// BumpStylesVer sets STYLES_VER to now, so the stylesheet's URL changes and browsers
// fetch the new custom.css.
func (s *ExtendCustomCSSService) BumpStylesVer(tenantCtx *tenant.Context) (int64, error) {
	if tenantCtx == nil || tenantCtx.Config == nil || tenantCtx.Config.BrandConfig == nil {
		return 0, fmt.Errorf("brand configuration not loaded")
	}
	newVersion := time.Now().Unix()
	// Bump the version on the published brand config (UpdateBrand copies it)
	if _, err := s.configService.UpdateBrand(tenantCtx, func(cfg *tenant.Config) error {
		cfg.BrandConfig.StylesVer = newVersion
		return nil
	}); err != nil {
		return 0, fmt.Errorf("update STYLES_VER: %w", err)
	}
	return newVersion, nil
}
