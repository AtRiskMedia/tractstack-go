package handlers

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/AtRiskMedia/tractstack-go/internal/application/services"
	"github.com/AtRiskMedia/tractstack-go/internal/domain/entities/content"
	"github.com/gin-gonic/gin"
)

// A pane's record of what made it goes only to a signed-in admin or editor, in
// the payloads the editor loads. Anyone else gets the panes as they are, and
// the record is not even read for them.
func TestWithPaneMetaIsForSignedInReadersOnly(t *testing.T) {
	gin.SetMode(gin.TestMode)
	record := map[string]map[string]json.RawMessage{
		"a": {content.PaneMetaKeyMade: json.RawMessage(`[{"step":"creative-design","calls":[{"model":"claude-sonnet-5-5"}]}]`)},
	}

	serve := func(p *services.AdminPrincipal, find func([]string) (map[string]map[string]json.RawMessage, error)) (string, int) {
		t.Helper()
		reads := 0
		panes := []*content.PaneNode{{ID: "a", Title: "A", Slug: "a"}, nil, {ID: "b", Title: "B", Slug: "b"}}
		router := gin.New()
		router.GET("/payload", func(c *gin.Context) {
			if p != nil {
				setPrincipal(c, p)
			}
			c.Next()
		}, func(c *gin.Context) {
			withPaneMeta(c, panes, func(ids []string) (map[string]map[string]json.RawMessage, error) {
				reads++
				if strings.Join(ids, ",") != "a,b" {
					t.Errorf("asked for %v, want a and b", ids)
				}
				return find(ids)
			})
			c.JSON(http.StatusOK, gin.H{"paneNodes": panes})
		})
		w := httptest.NewRecorder()
		router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/payload", nil))
		return w.Body.String(), reads
	}
	found := func([]string) (map[string]map[string]json.RawMessage, error) { return record, nil }

	for _, role := range []string{"admin", "editor"} {
		body, reads := serve(&services.AdminPrincipal{Sub: "u", Role: role}, found)
		if reads != 1 || !strings.Contains(body, `"meta":{"made":[{"step":"creative-design"`) {
			t.Errorf("%s: %d reads, body %s", role, reads, body)
		}
		if strings.Count(body, `"meta"`) != 1 {
			t.Errorf("%s: pane b has no record and should have no meta field: %s", role, body)
		}
	}

	body, reads := serve(nil, found)
	if reads != 0 {
		t.Errorf("the record was read %d times for a visitor", reads)
	}
	if strings.Contains(body, "meta") || strings.Contains(body, "claude") {
		t.Errorf("a visitor was sent the record: %s", body)
	}

	// A read that fails leaves the panes without meta; the payload is still sent.
	body, _ = serve(&services.AdminPrincipal{Sub: "u", Role: "admin"}, func([]string) (map[string]map[string]json.RawMessage, error) {
		return nil, errors.New("database is away")
	})
	if strings.Contains(body, "meta") || !strings.Contains(body, `"id":"a"`) {
		t.Errorf("after a failed read: %s", body)
	}
}

// Only known keys of a sane size are stored.
func TestValidPaneMeta(t *testing.T) {
	ok := map[string]json.RawMessage{content.PaneMetaKeyMade: json.RawMessage(`[{"step":"paste-html"}]`), content.PaneMetaKeyBrief: json.RawMessage(`{"topic":"t"}`)}
	if err := content.ValidPaneMeta(ok); err != nil {
		t.Errorf("a record was refused: %v", err)
	}
	if err := content.ValidPaneMeta(map[string]json.RawMessage{content.PaneMetaKeyMade: json.RawMessage(`null`)}); err != nil {
		t.Errorf("a null, which deletes the key, was refused: %v", err)
	}
	if err := content.ValidPaneMeta(nil); err != nil {
		t.Errorf("no meta was refused: %v", err)
	}
	for name, bad := range map[string]map[string]json.RawMessage{
		"an unknown key": {"notes": json.RawMessage(`"the user's words"`)},
		"not JSON":       {content.PaneMetaKeyMade: json.RawMessage(`[{`)},
		"too large":      {content.PaneMetaKeyMade: json.RawMessage(`"` + strings.Repeat("x", 17*1024) + `"`)},
	} {
		if err := content.ValidPaneMeta(bad); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
}
