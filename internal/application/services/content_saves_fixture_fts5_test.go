//go:build fts5

package services

import (
	"database/sql"
	"fmt"
	"log/slog"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/domain/entities/content"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/caching/manager"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/caching/types"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/database"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/observability/logging"
	pdb "github.com/AtRiskMedia/tractstack-go/internal/infrastructure/persistence/database"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/persistence/tursoretry"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/persistence/tursoretry/tursotest"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
)

// savesTest is a site on the Turso stand-in: page sf (slug page, menu m) holds panes a and b,
// page sf2 (slug other) holds a, and pane a is hidden until a visitor answers "tea".
type savesTest struct {
	*testing.T
	ctx       *tenant.Context
	local     *sql.DB
	srv       *tursotest.Server
	maps      *ContentMapService
	pages     *StoryFragmentService
	panes     *PaneService
	menus     *MenuService
	resources *ResourceService
	beliefs   *BeliefService
	registry  *BeliefRegistryService
	fragments *FragmentService
	jobs      chan rebuildJob // nobody empties it
}

func newSavesTest(t *testing.T) *savesTest {
	t.Helper()
	local, err := sql.Open("sqlite3", database.SQLiteDSN(filepath.Join(t.TempDir(), "site.db")))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = local.Close() })
	if err := database.NewTableCreator().CreateSchema(t.Context(), local); err != nil {
		t.Fatal(err)
	}
	x := &savesTest{T: t, local: local, srv: tursotest.NewOver(t, local), jobs: make(chan rebuildJob, 100)}
	x.exec(`INSERT INTO tractstacks (id, title, slug) VALUES ('ts', 'T', 'ts')`)
	x.exec(`INSERT INTO menus (id, title, theme, options_payload) VALUES ('m', 'Menu', 't', '[]'), ('m2', 'Second', 't', '[]')`)
	x.exec(`INSERT INTO beliefs (id, title, slug, scale) VALUES ('tea', 'Tea', 'tea', 'yn')`)
	x.exec(`INSERT INTO storyfragments (id, title, slug, tractstack_id, menu_id) VALUES ('sf', 'Page', 'page', 'ts', 'm'), ('sf2', 'Other', 'other', 'ts', NULL)`)
	x.exec(`INSERT INTO panes (id, title, slug, options_payload, pane_type) VALUES ('a', 'A', 'a', '{"heldBeliefs":{"tea":["BELIEVES_YES"]},"nodes":[]}', 'component'), ('b', 'B', 'b', '{}', 'component')`)
	x.exec(`INSERT INTO storyfragment_panes (id, storyfragment_id, pane_id, weight) VALUES ('1', 'sf', 'a', 0), ('2', 'sf', 'b', 1), ('3', 'sf2', 'a', 0)`)

	connector, err := tursoretry.NewConnector(x.srv.URL, "test-token")
	if err != nil {
		t.Fatal(err)
	}
	turso := sql.OpenDB(connector)
	t.Cleanup(func() { _ = turso.Close() })
	logger, err := logging.NewChanneledLogger(&logging.LoggerConfig{
		DefaultLevel:    slog.LevelError + 4, // the failures below are meant
		ChannelLevels:   make(map[logging.Channel]slog.Level),
		TimestampFormat: time.RFC3339,
	})
	if err != nil {
		t.Fatal(err)
	}
	cache := manager.NewManager(logger)
	cache.InitializeTenant("saves")
	x.ctx = &tenant.Context{
		TenantID:     "saves",
		Config:       &tenant.Config{TenantID: "saves", BrandConfig: &types.BrandConfig{HomeSlug: "page"}},
		Database:     &tenant.Database{Conn: turso, TenantID: "saves"},
		CacheManager: cache,
		Logger:       logger,
	}
	x.services(logger)
	return x
}

func (x *savesTest) services(logger *logging.ChanneledLogger) {
	x.maps = NewContentMapService(logger)
	x.registry = NewBeliefRegistryService(logger)
	x.panes = NewPaneService(logger, &RegistryRebuildOrchestrator{logger: logger, jobQueue: x.jobs}, nil, nil)
	x.pages = NewStoryFragmentService(logger, NewSessionBeliefService(), x.registry)
	x.menus = NewMenuService(logger)
	x.beliefs = NewBeliefService(logger)
	x.resources = NewResourceService(logger, NewImageFileService(logger))
	x.fragments = NewFragmentService(nil, NewSessionBeliefService(), NewBeliefEvaluationService(), logger, nil)
}

func (x *savesTest) enriched(page *content.StoryFragmentNode) *content.StoryFragmentNode {
	return x.pages.EnrichWithMetadata(x.ctx, page, "")
}

func (x *savesTest) rebuildRegistry(id string) error {
	_, err := x.registry.Refresh(x.ctx, id)
	return err
}

func (x *savesTest) exec(statement string) {
	x.Helper()
	if _, err := x.local.Exec(statement); err != nil {
		x.Fatalf("%s: %v", statement, err)
	}
}

// stored returns the first column of a query on the database itself, joined with spaces.
func (x *savesTest) stored(query string) string {
	x.Helper()
	rows, err := x.local.Query(query)
	if err != nil {
		x.Fatal(err)
	}
	defer rows.Close()
	var values []string
	for rows.Next() {
		var value string
		if err := rows.Scan(&value); err != nil {
			x.Fatal(err)
		}
		values = append(values, value)
	}
	return strings.Join(values, " ")
}

func (x *savesTest) want(what string, got, want any) {
	x.Helper()
	if fmt.Sprint(got) != fmt.Sprint(want) {
		x.Errorf("%s = %v, want %v", what, got, want)
	}
}

// inMap returns an item's title in the content map.
func (x *savesTest) inMap(id string) string {
	items, err := x.maps.GetCachedContentMap(x.ctx)
	if err != nil {
		return err.Error()
	}
	for _, item := range items {
		if item.ID == id {
			return item.Title
		}
	}
	return "(absent)"
}

func (x *savesTest) page(id string) string {
	page, err := x.pages.GetByID(x.ctx, id)
	if err != nil || page == nil {
		return fmt.Sprint("(none) ", err)
	}
	return fmt.Sprint(page.Title, page.PaneIDs)
}

func (x *savesTest) savePage(title string, panes, topics []string) error {
	description := "About " + title
	menu := "m"
	return x.pages.UpdateComplete(x.ctx, &content.StoryFragmentCompletePayload{
		StoryFragmentNode: content.StoryFragmentNode{ID: "sf", Title: title, Slug: "page", TractStackID: "ts", MenuID: &menu, PaneIDs: panes},
		Topics:            topics, Description: &description,
	})
}

// paneBody is a pane as the editor sends it, with one paragraph.
func paneBody(id, slug, text string) map[string]any {
	return map[string]any{"id": id, "title": text, "slug": slug, "optionsPayload": map[string]any{"nodes": []any{
		map[string]any{"id": id + "-m", "parentId": id, "nodeType": "Markdown"},
		map[string]any{"id": id + "-p", "parentId": id + "-m", "nodeType": "TagElement", "tagName": "p"},
		map[string]any{"id": id + "-t", "parentId": id + "-p", "nodeType": "TagElement", "tagName": "text", "copy": text},
	}}}
}

func (x *savesTest) savePanes(panes ...map[string]any) error {
	_, err := x.panes.BulkProcessPanes(x.ctx, panes, nil)
	return err
}

// view is a page view; it returns the HTML of the page's panes in their order.
func (x *savesTest) view(slug string) (string, error) {
	page, err := x.pages.GetBySlug(x.ctx, slug)
	if err != nil || page == nil {
		return "", err
	}
	page = x.enriched(page)
	html, _, err := x.fragments.GenerateFragmentBatch(x.ctx, page.PaneIDs, "", page.ID)
	var all strings.Builder
	for _, id := range page.PaneIDs {
		all.WriteString(html[id])
	}
	return all.String(), err
}

// seen returns the requests since the last call that contain any of the texts, or all of them.
func (x *savesTest) seen(texts ...string) int {
	n := 0
	for _, request := range x.srv.Seen() {
		if len(texts) == 0 || slices.ContainsFunc(texts, func(text string) bool { return strings.Contains(request, text) }) {
			n++
		}
	}
	return n
}

// lostAnswer runs call while the stand-in runs a request that contains match and never
// answers it.
func (x *savesTest) lostAnswer(match string, call func() error) error {
	old := pdb.QueryTimeout
	pdb.QueryTimeout = 400 * time.Millisecond
	x.srv.StallAfter(match)
	defer func() {
		x.srv.StallAfter("")
		pdb.QueryTimeout = old
	}()
	return call()
}

// during runs save while read has had its answer from the database, for the request that
// contains match, and has not yet used it.
func (x *savesTest) during(match string, read, save func() error) {
	x.Helper()
	ran, release := x.srv.Hold(match)
	done := make(chan error, 1)
	go func() { done <- read() }()
	select {
	case <-ran:
	case err := <-done:
		release()
		x.Fatalf("the read sent no %q: %v", match, err)
	}
	if err := save(); err != nil {
		x.Error(err)
	}
	release()
	if err := <-done; err != nil {
		x.Error(err)
	}
}
