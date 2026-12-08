//go:build fts5

package routes

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/AtRiskMedia/tractstack-go/internal/application/services"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/database"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/observability/logging"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
	"github.com/AtRiskMedia/tractstack-go/pkg/config"
	_ "github.com/mattn/go-sqlite3"
)

// A hook is not removed while a pane shows it, or while a link, impression or widget of a
// pane opens it in a window. A hook with a longer name is another hook.
func TestHookInUseIsNotRemoved(t *testing.T) {
	const hook = "Live"
	for name, payload := range map[string]string{
		"shown by a pane":     `{"codeHookTarget":"Live"}`,
		"opened by a link":    `{"nodes":[{"tagName":"a","buttonPayload":{"callbackPayload":"(modal (codehook Live))"}}]}`,
		"only a longer name":  `{"codeHookTarget":"Live-two","nodes":[{"buttonPayload":{"callbackPayload":"(modal (codehook Live-two))"}}]}`,
		"only a text with it": `{"nodes":[{"copy":"Live"}]}`,
	} {
		t.Run(name, func(t *testing.T) {
			previous := config.BackendPath
			config.BackendPath = filepath.Join(t.TempDir(), "t8k-go-server")
			t.Cleanup(func() { config.BackendPath = previous })
			if _, err := tenant.EnsureTenantRegistry(); err != nil {
				t.Fatal(err)
			}
			dir := filepath.Join(config.BackendPath, "config", "default")
			if err := os.MkdirAll(dir, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, "env.json"), []byte(`{"JWT_SECRET":"x"}`), 0o600); err != nil {
				t.Fatal(err)
			}
			if _, err := tenant.UpdateRegistry(func(r *tenant.Registry) error {
				r.Tenants["default"] = tenant.Info{TenantID: "default", Domains: []string{"*"}, Status: "active", DatabaseType: "sqlite3"}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			loggerConfig := logging.DefaultLoggerConfig()
			loggerConfig.OutputToFile = false
			loggerConfig.OutputToConsole = false
			logger, err := logging.NewChanneledLogger(loggerConfig)
			if err != nil {
				t.Fatal(err)
			}
			manager, err := tenant.NewManager(logger)
			if err != nil {
				t.Fatal(err)
			}
			ctx, err := manager.NewContextFromID("default")
			if err != nil {
				t.Fatal(err)
			}
			if err := database.NewTableCreator().CreateSchema(t.Context(), ctx.Database.Conn); err != nil {
				t.Fatal(err)
			}
			if _, err := ctx.Database.Conn.Exec(`INSERT INTO panes (id, title, slug, options_payload, pane_type) VALUES ('p1', 'Pane', 'pane', ?, 'Pane')`, payload); err != nil {
				t.Fatal(err)
			}
			blade := filepath.Join(services.SourceRoot(config.BackendPath), "src", "pages", "codehooks", hook+".astro")
			if err := os.MkdirAll(filepath.Dir(blade), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(blade, []byte("x"), 0o644); err != nil {
				t.Fatal(err)
			}
			registry := services.NewExtendRegistryService(logger)
			registry.SetUsageService(services.NewExtendUsageService(manager, logger))

			_, err = registry.DeleteHook("default", hook)
			_, statErr := os.Stat(blade)
			if strings.HasPrefix(name, "only") {
				if err != nil || !os.IsNotExist(statErr) {
					t.Errorf("not removed: %v, %v", err, statErr)
				}
				return
			}
			inUse, ok := err.(*services.ErrHookInUse)
			if !ok || len(inUse.Usages) != 1 || inUse.Usages[0].PaneID != "p1" || statErr != nil {
				t.Errorf("err %v, blade %v; want the pane named and the blade kept", err, statErr)
			}
		})
	}
}
