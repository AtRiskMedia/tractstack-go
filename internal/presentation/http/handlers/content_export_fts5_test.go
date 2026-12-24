//go:build fts5

package handlers

import (
	"archive/zip"
	"bytes"
	"net/http"
	"strings"
	"testing"

	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
	"github.com/AtRiskMedia/tractstack-go/internal/testsupport"
	"github.com/gin-gonic/gin"
	_ "github.com/mattn/go-sqlite3"
)

// The export answers 200 with a whole zip, and 500 with no zip when the database fails
// partway, instead of a 200 with a truncated zip.
func TestExportContentWholeZipOrError(t *testing.T) {
	tempBackend(t)
	gin.SetMode(gin.TestMode)
	db := testsupport.SchemaDB(t)
	tenantCtx := &tenant.Context{TenantID: "default", Database: &tenant.Database{Conn: db}}
	router := gin.New()
	router.GET("/config/export", func(c *gin.Context) { c.Set("tenant", tenantCtx) }, (&ConfigHandlers{logger: testsupport.QuietLogger(t)}).ExportContent)

	recorder := serve(router, http.MethodGet, "/config/export", "")
	if recorder.Code != http.StatusOK || recorder.Header().Get("Content-Type") != "application/zip" ||
		!strings.Contains(recorder.Header().Get("Content-Disposition"), "content-export.zip") {
		t.Fatalf("export = %d %q %q", recorder.Code, recorder.Header().Get("Content-Type"), recorder.Header().Get("Content-Disposition"))
	}
	body := recorder.Body.Bytes()
	if _, err := zip.NewReader(bytes.NewReader(body), int64(len(body))); err != nil {
		t.Fatalf("not a whole zip: %v", err)
	}

	// A table the export reads is gone: the export fails partway.
	if _, err := db.Exec(`DROP TABLE markdowns`); err != nil {
		t.Fatal(err)
	}
	recorder = serve(router, http.MethodGet, "/config/export", "")
	if recorder.Code != http.StatusInternalServerError || recorder.Header().Get("Content-Type") == "application/zip" {
		t.Errorf("failed export = %d %q, want 500 and no zip", recorder.Code, recorder.Header().Get("Content-Type"))
	}
}
