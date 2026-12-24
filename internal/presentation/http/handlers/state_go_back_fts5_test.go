//go:build fts5

package handlers

import (
	"encoding/json"
	"html"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/application/services"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/messaging"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
	"github.com/AtRiskMedia/tractstack-go/internal/presentation/templates"
	"github.com/AtRiskMedia/tractstack-go/internal/testsupport"
	pkgconfig "github.com/AtRiskMedia/tractstack-go/pkg/config"
	"github.com/gin-gonic/gin"
)

var goBackVals = regexp.MustCompile(`title="Go Back"[\s\S]*?hx-vals='([^']*)'`)

// Closing a section with "Go Back" sends the visitor to the pane whose button or widget
// opened it: from a stored page, through the section's own rendered button, to the update
// the page receives.
func TestGoBackScrollsToThePaneThatOpenedTheSection(t *testing.T) {
	gin.SetMode(gin.TestMode)
	tempBackend(t)
	previous := pkgconfig.EnableMultiTenant
	pkgconfig.EnableMultiTenant = false
	t.Cleanup(func() { pkgconfig.EnableMultiTenant = previous })
	for rel, body := range map[string]string{
		"t8k/tenants.json":   `{"tenants":{"default":{"tenantId":"default","domains":["*"],"status":"active"}}}`,
		"default/env.json":   `{"JWT_SECRET":"go-back-test-secret"}`,
		"default/brand.json": `{"ADMIN_EMAIL":"admin@example.com"}`,
	} {
		path := filepath.Join(pkgconfig.BackendPath, "config", rel)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	logger := testsupport.QuietLogger(t)
	manager, err := tenant.NewManager(logger)
	if err != nil {
		t.Fatal(err)
	}
	manager.RunStartupMigrations()
	tenantCtx, err := manager.NewContextFromID("default")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = tenantCtx.Database.Conn.Close() })

	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := tenantCtx.Database.Conn.Exec(query, args...); err != nil {
			t.Fatalf("%s: %v", query, err)
		}
	}
	for _, belief := range []string{"Persona", "likes", "size", "mood", "secret"} {
		exec(`INSERT INTO beliefs (id, title, slug, scale) VALUES (?, ?, ?, 'custom')`, "b-"+belief, belief, belief)
	}
	exec(`INSERT INTO tractstacks (id, title, slug) VALUES ('ts', 'T', 'go-back-ts')`)
	exec(`INSERT INTO storyfragments (id, title, slug, tractstack_id) VALUES ('page', 'Page', 'go-back-page', 'ts')`)

	button := func(action string) string {
		return `{"nodes":[{"id":"n1","nodeType":"TagElement","tagName":"button","buttonPayload":{"callbackPayload":"` + action + `"}}]}`
	}
	// A widget sets its belief to any of its answers.
	widget := func(kind, belief string) string {
		return `{"nodes":[{"id":"n1","nodeType":"TagElement","tagName":"code","copy":"` + kind + `(` + belief + `)","codeHookParams":["` + belief + `"]}]}`
	}
	page := []struct{ id, options string }{
		{"lead-far", button("(identifyAs (Persona Lead))")},
		{"creative", `{"htmlAst":{"css":"","tree":[{"tag":"div","children":[{"tag":"button","attrs":{"data-callback":"(declare (likes BELIEVES_YES))"}}]}]}}`},
		{"lead-near", button("(identifyAs (Persona Lead))")},
		{"agency", button("(identifyAs (Persona Agency))")},
		{"lead-hidden", `{"heldBeliefs":{"secret":["BELIEVES_YES"]},"nodes":[{"id":"n1","nodeType":"TagElement","tagName":"button","buttonPayload":{"callbackPayload":"(identifyAs (Persona Lead))"}}]}`},
		{"mood-widget", widget("toggle", "mood")},
		{"section-lead", `{"heldBeliefs":{"Persona":["Lead"],"LINKED-BELIEFS":["mood"]}}`},
		{"section-likes", `{"heldBeliefs":{"likes":["BELIEVES_YES"]}}`},
		{"section-size", `{"heldBeliefs":{"size":["BELIEVES_YES"]}}`},
		{"section-orphan", `{"heldBeliefs":{"secret":["BELIEVES_NO"]}}`},
		{"size-widget", widget("belief", "size")},
		{"size-widget-far", widget("belief", "size")},
	}
	var order []string
	for i, pane := range page {
		exec(`INSERT INTO panes (id, title, slug, pane_type, options_payload) VALUES (?, ?, ?, 'component', ?)`, pane.id, pane.id, "gb-"+pane.id, pane.options)
		exec(`INSERT INTO storyfragment_panes (id, storyfragment_id, pane_id, weight) VALUES (?, 'page', ?, ?)`, "sp-"+pane.id, pane.id, i)
		order = append(order, pane.id)
	}
	// Panes already cached come first when a page's panes are loaded together: the target
	// must follow the page, not the load.
	if _, err := tenantCtx.PaneRepo().FindByID("default", "size-widget-far"); err != nil {
		t.Fatal(err)
	}

	registry := services.NewBeliefRegistryService(logger)
	if _, err := registry.Refresh(tenantCtx, "page"); err != nil {
		t.Fatal(err)
	}
	evaluator := services.NewBeliefEvaluationService()
	beliefSessions := services.NewSessionBeliefService()
	fragments := services.NewFragmentService(services.NewWidgetContextService(beliefSessions), beliefSessions, evaluator, logger, templates.NewUnsetButtonRenderer())
	broadcast := services.NewBeliefBroadcastService(tenantCtx.CacheManager, registry, manager)
	sse := messaging.NewSSEBroadcaster(logger)
	state := NewStateHandlers(services.NewEventProcessingService(broadcast, evaluator, logger), sse, logger)
	sessions := services.NewSessionService(broadcast, logger)

	router := gin.New()
	router.POST("/api/v1/state", func(c *gin.Context) { c.Set("tenant", tenantCtx) }, state.PostState)

	for _, test := range []struct{ name, belief, value, object, section, want string }{
		{"the nearest button above with the same answer, never a hidden pane or a linked belief's", "Persona", "", "Lead", "section-lead", "lead-near"},
		{"a button of a creative pane", "likes", "BELIEVES_YES", "", "section-likes", "creative"},
		{"a widget below when none is above", "size", "BELIEVES_YES", "", "section-size", "size-widget"},
		{"nothing on the page gives the answer", "secret", "BELIEVES_NO", "", "section-orphan", ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			sessionID := "go-back-" + test.section
			if result := sessions.ProcessVisitRequest(&services.VisitRequest{SessionID: &sessionID}, "page", tenantCtx); !result.Success {
				t.Fatalf("visit = %+v", result)
			}
			stream := sse.AddClientWithSession("default", sessionID)
			post := func(form url.Values) (target string) {
				t.Helper()
				req := httptest.NewRequest(http.MethodPost, "/api/v1/state", strings.NewReader(form.Encode()))
				req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
				req.Header.Set("X-TractStack-Session-ID", sessionID)
				req.Header.Set("X-StoryFragment-ID", "page")
				w := httptest.NewRecorder()
				router.ServeHTTP(w, req)
				if w.Code != http.StatusOK {
					t.Fatalf("state = %d %s", w.Code, w.Body.String())
				}
				select {
				case message := <-stream:
					var update struct {
						Updates []struct {
							GotoPaneID string `json:"gotoPaneId"`
						} `json:"updates"`
					}
					_, data, _ := strings.Cut(message, "data: ")
					if err := json.Unmarshal([]byte(strings.TrimSpace(data)), &update); err != nil || len(update.Updates) != 1 {
						t.Fatalf("update %q: %v", message, err)
					}
					return update.Updates[0].GotoPaneID
				case <-time.After(2 * time.Second):
					t.Fatal("no update reached the page")
					return ""
				}
			}

			answer := url.Values{"beliefId": {test.belief}, "beliefType": {"Belief"}, "beliefValue": {test.value}, "beliefObject": {test.object}}
			post(answer)

			fragment, err := fragments.GenerateFragment(tenantCtx, test.section, sessionID, "page")
			if err != nil {
				t.Fatal(err)
			}
			found := goBackVals.FindStringSubmatch(fragment)
			if found == nil {
				// The test sections are empty panes; the button goes into the pane's own div.
				t.Fatalf("the opened section has no Go Back button: %s", fragment)
			}
			var vals map[string]string
			if err := json.Unmarshal([]byte(html.UnescapeString(found[1])), &vals); err != nil {
				t.Fatal(err)
			}
			form := url.Values{}
			for key, value := range vals {
				form.Set(key, value)
			}
			if got := post(form); got != test.want {
				t.Errorf("Go Back goes to %q, want %q", got, test.want)
			}
		})
	}
}
