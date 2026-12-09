package bulk

import (
	"errors"
	"testing"

	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/observability/logging"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/persistence/database"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/persistence/tursoretry/tursotest"
)

// A scan whose read is cut short returns the error. Its partial list would show content
// that is in use as unused, and unused content may be deleted.
func TestScansReturnACutRead(t *testing.T) {
	config := logging.DefaultLoggerConfig()
	config.OutputToFile, config.OutputToConsole = false, false
	logger, err := logging.NewChanneledLogger(config)
	if err != nil {
		t.Fatal(err)
	}
	type scan func(*DependencyScanner) error
	dependencies := func(f func(*DependencyScanner, string) (map[string][]string, error)) scan {
		return func(ds *DependencyScanner) error { _, err := f(ds, "default"); return err }
	}
	allIDs := func(ds *DependencyScanner) error { _, err := ds.ScanAllContentIDs("default"); return err }
	for _, c := range []struct {
		name string
		scan scan
		cut  []string
	}{
		{"all ids", allIDs, []string{"SELECT id FROM storyfragments", "SELECT id FROM panes", "SELECT id FROM menus", "SELECT id FROM files", "SELECT id FROM beliefs"}},
		{"pages", dependencies((*DependencyScanner).ScanStoryFragmentDependencies), []string{"SELECT id FROM storyfragments", "FROM menus"}},
		{"panes", dependencies((*DependencyScanner).ScanPaneDependencies), []string{"SELECT id FROM panes", "FROM storyfragment_panes"}},
		{"menus", dependencies((*DependencyScanner).ScanMenuDependencies), []string{"SELECT id FROM menus", "FROM storyfragments"}},
		{"files", dependencies((*DependencyScanner).ScanFileDependencies), []string{"SELECT id FROM files", "FROM file_panes", "FROM file_resources", "FROM panes"}},
		{"beliefs", dependencies((*DependencyScanner).ScanBeliefDependencies), []string{"SELECT id FROM beliefs", "FROM panes"}},
	} {
		whole := NewDependencyScanner(&database.DB{DB: tursotest.OpenCut(t, "no such query")}, logger)
		if err := c.scan(whole); err != nil {
			t.Errorf("%s, nothing cut: %v", c.name, err)
		}
		for _, query := range c.cut {
			ds := NewDependencyScanner(&database.DB{DB: tursotest.OpenCut(t, query)}, logger)
			if err := c.scan(ds); !errors.Is(err, tursotest.ErrCut) {
				t.Errorf("%s, %q cut: err = %v, want the cut", c.name, query, err)
			}
		}
	}
}
