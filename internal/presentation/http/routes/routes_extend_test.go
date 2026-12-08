package routes

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/AtRiskMedia/tractstack-go/internal/application/container"
	"github.com/AtRiskMedia/tractstack-go/internal/application/services"
	"github.com/AtRiskMedia/tractstack-go/pkg/config"
)

// New file and Delete in Extend: a new path is created, an existing one answers 409 and
// keeps its content, one of the package's blades answers 400; a file the site needs is not
// deleted.
func TestExtendFileRoutes(t *testing.T) {
	site := newRoutesTestSiteWith(t, allConnectedEnv(), func(c *container.Container) {
		c.ExtendSourceService = services.NewExtendSourceService(c.Logger)
	})
	custom := filepath.Join(services.SourceRoot(config.BackendPath), "src", "custom")
	if err := os.MkdirAll(custom, 0o755); err != nil {
		t.Fatal(err)
	}
	mine := filepath.Join(custom, "customHelpers.ts")
	if err := os.WriteFile(mine, []byte("mine"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		body string
		code int
		want string
	}{
		{`{"path":"src/custom/New.astro"}`, http.StatusOK, `"ok":true`},
		{`{"path":"src/custom/customHelpers.ts"}`, http.StatusConflict, "file already exists: src/custom/customHelpers.ts"},
		{`{"path":"src/pages/codehooks/youtube-latest.astro"}`, http.StatusBadRequest, "core blade"},
		{`{}`, http.StatusBadRequest, "path required"},
	} {
		request := httptest.NewRequest(http.MethodPost, "/api/v1/extend/source/file", strings.NewReader(tc.body))
		request.Header.Set("Content-Type", "application/json")
		request.Header.Set("Authorization", "Bearer "+site.token)
		recorder := httptest.NewRecorder()
		site.router.ServeHTTP(recorder, request)
		if recorder.Code != tc.code || !strings.Contains(recorder.Body.String(), tc.want) {
			t.Errorf("%s: %d %s; want %d %s", tc.body, recorder.Code, recorder.Body.String(), tc.code, tc.want)
		}
	}
	for target, want := range map[string]int{
		"src/custom/New.astro":        http.StatusOK,
		"src/custom/customHelpers.ts": http.StatusConflict,
		"src/lib/x.ts":                http.StatusBadRequest,
		"src/custom/none.ts":          http.StatusNotFound,
	} {
		request := httptest.NewRequest(http.MethodDelete, "/api/v1/extend/source/file?path="+target, nil)
		request.Header.Set("Authorization", "Bearer "+site.token)
		recorder := httptest.NewRecorder()
		site.router.ServeHTTP(recorder, request)
		if recorder.Code != want {
			t.Errorf("delete %s: %d %s; want %d", target, recorder.Code, recorder.Body.String(), want)
		}
	}
	if got, err := os.ReadFile(mine); err != nil || string(got) != "mine" {
		t.Errorf("existing file = %q, %v", got, err)
	}
	if _, err := os.Stat(filepath.Join(custom, "New.astro")); !os.IsNotExist(err) {
		t.Error("the deleted file is still there")
	}
}
