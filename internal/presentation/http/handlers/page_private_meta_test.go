package handlers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/AtRiskMedia/tractstack-go/internal/application/services"
	"github.com/AtRiskMedia/tractstack-go/internal/domain/entities/content"
	"github.com/gin-gonic/gin"
)

// A page's story record goes only to a signed-in admin or editor. Anyone else gets the
// page without it, and with its striping, which the public page is drawn from. The page
// held in the cache is never changed.
func TestPageForHidesPrivateMeta(t *testing.T) {
	gin.SetMode(gin.TestMode)
	page := &content.StoryFragmentNode{
		ID: "sf", Title: "Page", Slug: "page", PaneIDs: []string{"a"},
		Meta: map[string]json.RawMessage{
			content.MetaKeyStriping: json.RawMessage(`{"colours":["#ffffff","#f8fafc"]}`),
			content.MetaKeyStory:    json.RawMessage(`{"version":1,"resourceId":"vid","instances":{"m1":{"override":"secret prompt"}}}`),
		},
	}
	onlyRecord := &content.StoryFragmentNode{
		ID: "sf2", Title: "Other", Slug: "other",
		Meta: map[string]json.RawMessage{content.MetaKeyStory: json.RawMessage(`{"version":1}`)},
	}
	plain := &content.StoryFragmentNode{ID: "sf3", Title: "Plain", Slug: "plain"}

	serve := func(p *services.AdminPrincipal, node *content.StoryFragmentNode) map[string]any {
		t.Helper()
		router := gin.New()
		router.GET("/page", func(c *gin.Context) {
			if p != nil {
				setPrincipal(c, p)
			}
			c.Next()
		}, func(c *gin.Context) { c.JSON(http.StatusOK, pageFor(c, node)) })
		w := httptest.NewRecorder()
		router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/page", nil))
		var body map[string]any
		if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
			t.Fatalf("%s: %v", w.Body.String(), err)
		}
		return body
	}
	metaKeys := func(body map[string]any) int {
		meta, _ := body["meta"].(map[string]any)
		return len(meta)
	}

	for _, role := range []string{"admin", "editor"} {
		body := serve(&services.AdminPrincipal{Sub: "u", Role: role}, page)
		if metaKeys(body) != 2 {
			t.Errorf("%s: meta %v, want both keys", role, body["meta"])
		}
	}

	public := serve(nil, page)
	meta, _ := public["meta"].(map[string]any)
	if len(meta) != 1 || meta[content.MetaKeyStriping] == nil {
		t.Errorf("a visitor gets meta %v, want striping only", public["meta"])
	}
	if public["title"] != "Page" || public["slug"] != "page" {
		t.Errorf("the rest of the page changed: %v", public)
	}
	if _, has := serve(nil, onlyRecord)["meta"]; has {
		t.Error("a page whose only meta is private still sends a meta field to a visitor")
	}
	if got := serve(nil, plain); got["meta"] != nil || got["id"] != "sf3" {
		t.Errorf("a page with no meta: %v", got)
	}

	if len(page.Meta) != 2 || len(onlyRecord.Meta) != 1 {
		t.Fatal("the page itself was changed: it may be the cached node")
	}
	if page.ForPublic() == page {
		t.Error("a page with a private key was returned as it is")
	}
	if plain.ForPublic() != plain {
		t.Error("a page with nothing private was copied")
	}
	var none *content.StoryFragmentNode
	if none.ForPublic() != nil {
		t.Error("a missing page")
	}
}
