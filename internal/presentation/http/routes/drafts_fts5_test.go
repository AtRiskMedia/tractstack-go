//go:build fts5

package routes

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/AtRiskMedia/tractstack-go/internal/application/container"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/caching/adapters"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/caching/manager"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/database"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
	"github.com/AtRiskMedia/tractstack-go/internal/presentation/http/handlers"
	"github.com/AtRiskMedia/tractstack-go/pkg/config"
	"github.com/gin-gonic/gin"
)

// The words, names and ids of the draft these tests hide. The three words appear nowhere
// else, and never in a request, so one in an answer is a leak.
const (
	draftPageID   = "01JDRAFTPAGE000000000000AA"
	draftPaneID   = "01JDRAFTPANE000000000000AA"
	draftPageSlug = "hushpage"
	draftPaneSlug = "hushpane"
	draftTitle    = "Quokkatitle"
	draftWord     = "Zanzibarword"
	draftTopic    = "Umbrellatopic"
	livePageID    = "01JLIVEPAGE0000000000000AA"
	livePaneID    = "01JLIVEPANE0000000000000AA"
)

// draftsSite is a whole site: the real container and the real routes over a local
// database, with one published page besides the home page and one draft, both made
// through the API as StoryKeep makes them.
type draftsSite struct {
	*testing.T
	db     *sql.DB
	router *gin.Engine
	token  string
	sent   int
	// warm builds the charts' counts; there is no tenant manager here to do it when asked.
	warm func()
	// restart forgets every visitor, as a restarted server has.
	restart func()
}

func newDraftsSite(t *testing.T) *draftsSite {
	t.Helper()
	gin.SetMode(gin.TestMode)
	previous := config.BackendPath
	config.BackendPath = t.TempDir()
	t.Cleanup(func() { config.BackendPath = previous })

	dir := filepath.Join(config.BackendPath, "config", "default")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for name, value := range map[string]any{
		"env.json":   allConnectedEnv(),
		"brand.json": map[string]any{"HOME_SLUG": "hello", "SITE_INIT": true, "ADMIN_EMAIL": "a@example.com", "ADMIN_EMAIL_NAME": "Site"},
	} {
		data, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name), data, 0o600); err != nil {
			t.Fatal(err)
		}
	}

	db, err := sql.Open("sqlite3", database.SQLiteDSN(filepath.Join(t.TempDir(), "site.db")))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := database.NewTableCreator().CreateSchema(t.Context(), db); err != nil {
		t.Fatal(err)
	}
	for _, statement := range []string{
		`INSERT INTO tractstacks (id, title, slug) VALUES ('ts', 'Stack', 'stack')`,
		`INSERT INTO storyfragments (id, title, slug, tractstack_id) VALUES ('home', 'Home', 'hello', 'ts')`,
		`INSERT INTO resources (id, title, slug, category_slug, oneliner, options_payload) VALUES ('video', 'A video', 'a-video', 'bunny-video', '', '{"guid":"g","pageStoryFragmentId":"` + draftPageID + `"}')`,
	} {
		if _, err := db.Exec(statement); err != nil {
			t.Fatalf("%s: %v", statement, err)
		}
	}
	insertAdmin(t, db, "main-admin", "admin", true)

	cache := manager.NewManager(nil)
	services := container.NewContainer(nil, cache)
	cache.InitializeTenant("default")

	site := &draftsSite{T: t, db: db, token: signAdminToken(t, routesTestJWTSecret, "default", "main-admin", "admin", true)}
	site.router = gin.New()
	tenantContext := func() *tenant.Context {
		cfg, err := tenant.LoadTenantConfig("default", nil)
		if err != nil {
			t.Fatalf("load tenant config: %v", err)
		}
		return &tenant.Context{
			TenantID: "default", Config: cfg, Logger: services.Logger, CacheManager: cache,
			Database: &tenant.Database{Conn: db, TenantID: "default"},
		}
	}
	loadTenant := func(c *gin.Context) { c.Set("tenant", tenantContext()) }
	site.restart = func() { cache.InvalidateUserStateCache("default") }
	site.warm = func() {
		if err := services.WarmingService.WarmHourlyEpinetData(tenantContext(), adapters.NewWriteOnlyAnalyticsCacheAdapter(cache), 168); err != nil {
			t.Fatal(err)
		}
	}
	hooksAPI := site.router.Group("/api/v1/hooks")
	hooksAPI.Use(loadTenant)
	api := site.router.Group("/api/v1")
	api.Use(loadTenant)
	registerTenantRoutes(hooksAPI, api, services, handlers.NewSysOpHandlers(services),
		handlers.NewMultiTenantHandlers(services.MultiTenantService, services.Press, services.Logger), context.Background())

	site.makePage(livePageID, "open-page", "Open page", livePaneID, "open-pane", "Everyday words", "Everyday")
	site.publish(livePageID, true, http.StatusOK)
	site.makePage(draftPageID, draftPageSlug, draftTitle, draftPaneID, draftPaneSlug, draftWord, draftTopic)
	return site
}

func (s *draftsSite) send(method, path, body string, signedIn bool) *httptest.ResponseRecorder {
	request := httptest.NewRequest(method, path, strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	// Search wants a visitor's session, and slows one that asks often.
	s.sent++
	request.Header.Set("X-TractStack-Session-ID", fmt.Sprintf("session-%d", s.sent))
	if signedIn {
		request.Header.Set("Authorization", "Bearer "+s.token)
	}
	recorder := httptest.NewRecorder()
	s.router.ServeHTTP(recorder, request)
	return recorder
}

func (s *draftsSite) must(method, path, body string, want int) *httptest.ResponseRecorder {
	s.Helper()
	recorder := s.send(method, path, body, true)
	if recorder.Code != want {
		s.Fatalf("%s %s = %d %s, want %d", method, path, recorder.Code, recorder.Body.String(), want)
	}
	return recorder
}

// makePage makes a page of one pane as the editor's save does. It asks for the page to
// be published, which must be ignored.
func (s *draftsSite) makePage(id, slug, title, paneID, paneSlug, word, topic string) {
	s.Helper()
	nodes := fmt.Sprintf(`[{"id":"%[1]s-m","nodeType":"Markdown","parentId":"%[1]s","type":"markdown","markdownId":"%[1]s-md","defaultClasses":{},"parentClasses":[]},
		{"id":"%[1]s-p","nodeType":"TagElement","parentId":"%[1]s-m","tagName":"p"},
		{"id":"%[1]s-t","nodeType":"TagElement","parentId":"%[1]s-p","tagName":"text","copy":"%[2]s"}]`, paneID, word)
	s.must(http.MethodPost, "/api/v1/nodes/panes/bulk", fmt.Sprintf(`{"panes":[{"id":"%s","title":"%s pane","slug":"%s","isDecorative":false,"optionsPayload":{"nodes":%s}}]}`, paneID, title, paneSlug, nodes), http.StatusOK)
	page := fmt.Sprintf(`{"id":"%s","title":"%s","slug":"%s","tractStackId":"ts","paneIds":["%s"],"isPublished":true,"created":"2026-12-25T10:00:00Z","changed":"2026-12-25T10:00:00Z","topics":["%s"],"description":"%s in short"}`, id, title, slug, paneID, topic, word)
	s.must(http.MethodPost, "/api/v1/nodes/storyfragments/create", page, http.StatusCreated)
	s.must(http.MethodPut, "/api/v1/nodes/storyfragments/"+id+"/complete", page, http.StatusOK)
}

func (s *draftsSite) publish(id string, published bool, want int) {
	s.Helper()
	s.must(http.MethodPut, "/api/v1/nodes/storyfragments/"+id+"/published", fmt.Sprintf(`{"published":%v}`, published), want)
}

// unasked are the public routes the test below does not send a request to, each with why
// it cannot tell of a draft.
var unasked = map[string]string{
	"GET /api/v1/auth/sse": "an open stream; it sends the ids of the panes of the page the visitor is on",
}

// tellers asks every route, signed out, for the draft in every way it can be named. It
// returns the routes whose answer holds a word of it, or whose list holds an id or slug.
func (s *draftsSite) tellers() map[string]string {
	words := []string{draftTitle, draftWord, draftTopic}
	names := []string{draftPageID, draftPaneID, draftPageSlug, draftPaneSlug}
	ids := fmt.Sprintf(`"%s","%s"`, draftPageID, draftPaneID)
	// The first body names nothing, so a name in its answer is a leak; the second asks by id.
	bodies := []string{`{"categories":["bunny-video"]}`, fmt.Sprintf(
		`{"paneIds":[%[1]s],"storyFragmentIds":[%[1]s],"tractStackIds":[%[1]s,"ts"],"menuIds":[%[1]s],"beliefIds":[%[1]s],"fileIds":[%[1]s],"epinetIds":[%[1]s],"resourceIds":["video"]}`, ids)}
	// Part of each word, as a visitor would type it, then the whole of it.
	queries := []string{"", "?q=quokka", "?q=zanzibar", "?q=umbrella", "?term=quokkatitle", "?term=zanzibarword", "?term=umbrellatopic&topic=true"}

	tells := map[string]string{}
	for _, route := range s.router.Routes() {
		name := route.Method + " " + route.Path
		if _, skip := unasked[name]; skip {
			continue
		}
		named := strings.Contains(route.Path, ":")
		paths := []string{route.Path}
		if named {
			paths = nil
			for _, value := range append(slices.Clone(names), "ts", "stack", "home", "hello", "video", "a-video", livePageID, livePaneID) {
				paths = append(paths, routeParamPattern.ReplaceAllString(route.Path, value))
			}
		}
		for _, path := range paths {
			for _, query := range queries {
				for i, body := range bodies {
					if route.Method == http.MethodGet && i > 0 || route.Method != http.MethodGet && query != "" {
						continue
					}
					recorder := s.send(route.Method, path+query, body, false)
					answer := strings.ToLower(recorder.Body.String() + recorder.Header().Get("Location"))
					for _, word := range words {
						// A result repeats the term it was asked for; its id is what tells.
						if strings.Contains(answer, strings.ToLower(word)) && !strings.Contains(query, "term=") {
							tells[name] = fmt.Sprintf("%s%s, body %d: %d %s", path, query, i, recorder.Code, word)
						}
					}
					if named || i > 0 {
						continue // an error may repeat the name it was asked for
					}
					for _, secret := range names {
						if strings.Contains(answer, strings.ToLower(secret)) {
							tells[name] = fmt.Sprintf("%s%s: %d %s", path, query, recorder.Code, secret)
						}
					}
				}
			}
		}
	}
	return tells
}

// No public route tells of a draft. A route added later is asked too. Once the page is
// published the same questions find it, which shows that they are the right ones.
func TestNoPublicRouteTellsOfADraft(t *testing.T) {
	site := newDraftsSite(t)
	for route, told := range site.tellers() {
		t.Errorf("%s tells of a draft: %s", route, told)
	}

	site.publish(draftPageID, true, http.StatusOK)
	tells := site.tellers()
	for _, route := range []string{
		"GET /api/v1/content/full-map", "GET /api/v1/search/discover", "GET /api/v1/search/retrieve",
		"GET /api/v1/nodes/storyfragments", "POST /api/v1/nodes/storyfragments", "GET /api/v1/nodes/storyfragments/:id",
		"GET /api/v1/nodes/storyfragments/slug/:slug", "GET /api/v1/nodes/storyfragments/slug/:slug/full-payload",
		"GET /api/v1/nodes/storyfragments/slug/:slug/personalized-payload",
		"GET /api/v1/nodes/panes", "POST /api/v1/nodes/panes", "GET /api/v1/nodes/panes/:id", "GET /api/v1/nodes/panes/slug/:slug",
		"GET /api/v1/nodes/panes/:id/template", "GET /api/v1/fragments/panes/:id", "GET /api/v1/fragments/panes/:id/static",
		"POST /api/v1/fragments/panes", "POST /api/v1/nodes/resources",
	} {
		if tells[route] == "" {
			t.Errorf("%s does not tell of the page once it is published, so this test does not ask it well", route)
		}
	}
}

// What a visitor is told of the draft, by the routes that would tell of a page.
func TestADraftIsAPageThatDoesNotExist(t *testing.T) {
	site := newDraftsSite(t)
	get := func(path string, signedIn bool) (int, string) {
		recorder := site.send(http.MethodGet, "/api/v1"+path, "", signedIn)
		return recorder.Code, recorder.Body.String()
	}
	pageRoutes := []string{"/nodes/storyfragments/%s", "/nodes/storyfragments/slug/%s", "/nodes/storyfragments/slug/%s/full-payload", "/nodes/storyfragments/slug/%s/personalized-payload"}
	for i, route := range pageRoutes {
		name := draftPageSlug
		if i == 0 {
			name = draftPageID
		}
		code, body := get(fmt.Sprintf(route, name), false)
		missingCode, missingBody := get(fmt.Sprintf(route, "never-made"), false)
		if code != http.StatusNotFound || code != missingCode || body != missingBody {
			t.Errorf("%s: a draft answers %d %s, and a page that was never made %d %s", route, code, body, missingCode, missingBody)
		}
		if code, body := get(fmt.Sprintf(route, name), true); code != http.StatusOK || !strings.Contains(body, draftTitle) || !strings.Contains(body, `"isPublished":false`) {
			t.Errorf("%s, signed in = %d %.200s", route, code, body)
		}
	}
	for _, route := range []string{"/nodes/panes/" + draftPaneID, "/nodes/panes/slug/" + draftPaneSlug, "/nodes/panes/" + draftPaneID + "/template", "/fragments/panes/" + draftPaneID, "/fragments/panes/" + draftPaneID + "/static"} {
		if code, _ := get(route, false); code != http.StatusNotFound {
			t.Errorf("%s, signed out = %d, want 404", route, code)
		}
		if code, body := get(route, true); code != http.StatusOK {
			t.Errorf("%s, signed in = %d %.200s", route, code, body)
		}
	}

	// The same server, asked by staff and then by a visitor: the two lists never mix.
	for range 2 {
		if _, body := get("/content/full-map", true); !strings.Contains(body, draftPageSlug) || !strings.Contains(body, `"isPublished":false`) {
			t.Fatal("StoryKeep's list does not hold the draft")
		}
		_, body := get("/content/full-map", false)
		if strings.Contains(body, draftPageSlug) || strings.Contains(body, "isPublished") || !strings.Contains(body, "open-page") || !strings.Contains(body, "Everyday") {
			t.Fatalf("the visitor's list: %s", body)
		}
	}
	if _, body := get("/nodes/resources/video", false); strings.Contains(body, "pageStoryFragmentId") || !strings.Contains(body, `"guid"`) {
		t.Errorf("a visitor's video = %s", body)
	}
	if _, body := get("/nodes/resources/video", true); !strings.Contains(body, draftPageID) {
		t.Errorf("StoryKeep's video = %s", body)
	}
}

func TestPublishAndUnpublish(t *testing.T) {
	site := newDraftsSite(t)
	seen := func() (int, bool, bool) {
		page := site.send(http.MethodGet, "/api/v1/nodes/storyfragments/slug/"+draftPageSlug+"/personalized-payload", "", false)
		list := site.send(http.MethodGet, "/api/v1/content/full-map", "", false).Body.String()
		found := site.send(http.MethodGet, "/api/v1/search/retrieve?term="+draftWord, "", false).Body.String()
		return page.Code, strings.Contains(list, draftPageSlug), strings.Contains(found, draftPageID)
	}
	if code, listed, found := seen(); code != http.StatusNotFound || listed || found {
		t.Fatalf("a new page: %d, listed %v, found %v", code, listed, found)
	}
	etag := func() string {
		return site.send(http.MethodPost, "/api/v1/nodes/resources", `{"categories":["bunny-video"]}`, false).Header().Get("ETag")
	}
	before := etag()

	site.publish(draftPageID, true, http.StatusOK)
	if code, listed, found := seen(); code != http.StatusOK || !listed || !found {
		t.Fatalf("once published: %d, listed %v, found %v", code, listed, found)
	}
	if after := etag(); after == before || after == "" {
		t.Errorf("a visitor's list of videos keeps its tag %q when what it says changed", after)
	}
	// The feed is ordered by the changed date, so publishing sets it.
	var list struct {
		Data struct {
			Data []struct{ ID, Changed string } `json:"data"`
		} `json:"data"`
	}
	if err := json.Unmarshal(site.send(http.MethodGet, "/api/v1/content/full-map", "", false).Body.Bytes(), &list); err != nil {
		t.Fatal(err)
	}
	for _, item := range list.Data.Data {
		if item.ID == draftPageID && strings.HasPrefix(item.Changed, "2026-12-25T10:00:00") {
			t.Errorf("publishing did not set the changed date: %s", item.Changed)
		}
	}

	// A save neither publishes nor unpublishes, whatever it sends.
	page := fmt.Sprintf(`{"id":"%s","title":"%s","slug":"%s","tractStackId":"ts","paneIds":["%s"],"isPublished":false,"created":"2026-12-25T10:00:00Z"}`, draftPageID, draftTitle, draftPageSlug, draftPaneID)
	site.must(http.MethodPut, "/api/v1/nodes/storyfragments/"+draftPageID+"/complete", page, http.StatusOK)
	if code, _, _ := seen(); code != http.StatusOK {
		t.Fatalf("a save made a published page a draft: %d", code)
	}

	site.publish(draftPageID, false, http.StatusOK)
	if code, listed, found := seen(); code != http.StatusNotFound || listed || found {
		t.Fatalf("once unpublished: %d, listed %v, found %v", code, listed, found)
	}
	// Its panes and words stay hidden when the draft is deleted.
	site.must(http.MethodDelete, "/api/v1/nodes/storyfragments/"+draftPageID, "", http.StatusOK)
	if code := site.send(http.MethodGet, "/api/v1/nodes/panes/"+draftPaneID, "", false).Code; code != http.StatusNotFound {
		t.Errorf("the pane of a deleted draft = %d", code)
	}
}

func TestPublishRules(t *testing.T) {
	site := newDraftsSite(t)
	site.publish("home", false, http.StatusConflict)
	site.publish("home", true, http.StatusOK)
	site.publish("no-such-page", true, http.StatusNotFound)
	site.must(http.MethodPut, "/api/v1/nodes/storyfragments/"+draftPageID+"/published", `{}`, http.StatusBadRequest)
	if code := site.send(http.MethodPut, "/api/v1/nodes/storyfragments/"+draftPageID+"/published", `{"published":true}`, false).Code; code != http.StatusUnauthorized {
		t.Errorf("publishing signed out = %d", code)
	}

	// A draft cannot be made the home page.
	recorder := site.must(http.MethodPut, "/api/v1/config/brand", `{"HOME_SLUG":"`+draftPageSlug+`"}`, http.StatusBadRequest)
	if !strings.Contains(recorder.Body.String(), "published page") {
		t.Errorf("a draft as the home page: %s", recorder.Body.String())
	}
	site.must(http.MethodPut, "/api/v1/config/brand", `{"HOME_SLUG":"open-page"}`, http.StatusOK)

	// An old address that leads to a draft is not told; to a published page it is.
	page := fmt.Sprintf(`{"id":"%s","title":"%s","slug":"hush-moved","tractStackId":"ts","paneIds":["%s"],"created":"2026-12-25T10:00:00Z"}`, draftPageID, draftTitle, draftPaneID)
	site.must(http.MethodPut, "/api/v1/nodes/storyfragments/"+draftPageID+"/complete", page, http.StatusOK)
	moved := func() int {
		return site.send(http.MethodGet, "/api/v1/redirects/"+draftPageSlug, "", false).Code
	}
	if code := moved(); code != http.StatusNotFound {
		t.Errorf("the old address of a draft = %d", code)
	}
	site.publish(draftPageID, true, http.StatusOK)
	if code := moved(); code != http.StatusOK {
		t.Errorf("the old address of a published page = %d", code)
	}
}

// A site made before drafts is given the column by this statement, run by its owner, and
// every page it has stays published.
func TestASiteThatWasGivenTheColumn(t *testing.T) {
	site := newDraftsSite(t)
	for _, statement := range []string{
		`ALTER TABLE storyfragments DROP COLUMN is_published`,
		`ALTER TABLE storyfragments ADD COLUMN is_published BOOLEAN NOT NULL DEFAULT 1`,
	} {
		if _, err := site.db.Exec(statement); err != nil {
			t.Fatal(err)
		}
	}
	// Any write renews what the server holds of the site.
	site.publish(livePageID, false, http.StatusOK)
	site.publish(livePageID, true, http.StatusOK)
	for _, slug := range []string{"hello", "open-page"} {
		if code := site.send(http.MethodGet, "/api/v1/nodes/storyfragments/slug/"+slug+"/personalized-payload", "", false).Code; code != http.StatusOK {
			t.Errorf("/%s = %d after the column was added", slug, code)
		}
	}
	var published int
	if err := site.db.QueryRow(`SELECT count(*) FROM storyfragments WHERE is_published = 1`).Scan(&published); err != nil || published != 3 {
		t.Errorf("published pages = %d (%v), want all 3", published, err)
	}
}

// setEnv changes one setting of env.json, which each request of the test site reads.
func (s *draftsSite) setEnv(key string, value any) {
	s.Helper()
	path := filepath.Join(config.BackendPath, "config", "default", "env.json")
	data, err := os.ReadFile(path)
	if err != nil {
		s.Fatal(err)
	}
	env := map[string]any{}
	if err := json.Unmarshal(data, &env); err != nil {
		s.Fatal(err)
	}
	env[key] = value
	if data, err = json.Marshal(env); err != nil {
		s.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		s.Fatal(err)
	}
}
