//go:build fts5

package services

import (
	"database/sql"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/caching/manager"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/database"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/observability/logging"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
	"github.com/AtRiskMedia/tractstack-go/pkg/config"
	_ "github.com/mattn/go-sqlite3"
)

const imageDeleteTenant = "default"

// setupImageDeleteTest opens a file database through the server's DSN with the full
// schema, one image file row "f" and its two files on disk under a temp backend. It
// returns the service, the tenant context and the two disk paths.
func setupImageDeleteTest(t *testing.T) (*ImageFileService, *tenant.Context, []string) {
	t.Helper()
	previous := config.BackendPath
	config.BackendPath = t.TempDir()
	t.Cleanup(func() { config.BackendPath = previous })

	imageDir := filepath.Join(tenant.MediaPath(imageDeleteTenant), "images", "2026-12")
	if err := os.MkdirAll(imageDir, 0o755); err != nil {
		t.Fatal(err)
	}
	diskPaths := []string{filepath.Join(imageDir, "f_1920px.webp"), filepath.Join(imageDir, "f_600px.webp")}
	for _, path := range diskPaths {
		if err := os.WriteFile(path, []byte("image"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	db, err := sql.Open("sqlite3", database.SQLiteDSN(filepath.Join(t.TempDir(), "tractstack.db")))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := database.NewTableCreator().CreateSchema(db); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO files (id, filename, alt_description, url, src_set) VALUES ('f', 'f.webp', '', '/media/images/2026-12/f_1920px.webp', '/media/images/2026-12/f_1920px.webp 1920w, /media/images/2026-12/f_600px.webp 600w')`); err != nil {
		t.Fatal(err)
	}

	logger, err := logging.NewChanneledLogger(&logging.LoggerConfig{
		DefaultLevel:    slog.LevelError,
		ChannelLevels:   make(map[logging.Channel]slog.Level),
		TimestampFormat: time.RFC3339,
	})
	if err != nil {
		t.Fatal(err)
	}
	cacheManager := manager.NewManager(logger)
	cacheManager.InitializeTenant(imageDeleteTenant)
	tenantCtx := &tenant.Context{
		TenantID:     imageDeleteTenant,
		Config:       &tenant.Config{TenantID: imageDeleteTenant},
		Database:     &tenant.Database{Conn: db, TenantID: imageDeleteTenant},
		CacheManager: cacheManager,
		Logger:       logger,
	}
	return NewImageFileService(logger, NewContentMapService(logger)), tenantCtx, diskPaths
}

func imageRowCount(t *testing.T, tenantCtx *tenant.Context) int {
	t.Helper()
	var n int
	if err := tenantCtx.Database.Conn.QueryRow(`SELECT COUNT(*) FROM files WHERE id = 'f'`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// An image a pane still uses is not deleted, and its files stay on disk.
func TestImageFileDeleteInUseKeepsFiles(t *testing.T) {
	service, tenantCtx, diskPaths := setupImageDeleteTest(t)
	for _, statement := range []string{
		`INSERT INTO panes (id, title, slug, options_payload, pane_type) VALUES ('p', 'P', 'p', '{}', 'component')`,
		`INSERT INTO file_panes (id, file_id, pane_id) VALUES ('fp', 'f', 'p')`,
	} {
		if _, err := tenantCtx.Database.Conn.Exec(statement); err != nil {
			t.Fatal(err)
		}
	}

	if err := service.Delete(tenantCtx, "f"); err == nil {
		t.Fatal("deleting an image a pane uses passed")
	}
	if imageRowCount(t, tenantCtx) != 1 {
		t.Error("the image row is gone")
	}
	for _, path := range diskPaths {
		if _, err := os.Stat(path); err != nil {
			t.Errorf("%s: %v; the files of a kept image must stay", filepath.Base(path), err)
		}
	}
}

// An unused image loses its row and then its files.
func TestImageFileDeleteRemovesFilesAfterCommit(t *testing.T) {
	service, tenantCtx, diskPaths := setupImageDeleteTest(t)

	if err := service.Delete(tenantCtx, "f"); err != nil {
		t.Fatal(err)
	}
	if imageRowCount(t, tenantCtx) != 0 {
		t.Error("the image row is still there")
	}
	for _, path := range diskPaths {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Errorf("%s still exists (%v)", filepath.Base(path), err)
		}
	}
}
