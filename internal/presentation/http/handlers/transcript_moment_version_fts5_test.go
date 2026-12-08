//go:build fts5

package handlers

import (
	"database/sql"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/application/services"
	"github.com/AtRiskMedia/tractstack-go/internal/domain/entities/transcript"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/caching/manager"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/database"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/observability/logging"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
	"github.com/gin-gonic/gin"
	_ "github.com/mattn/go-sqlite3"
)

// The moment update route as the transcript workspace calls it: the version is
// required, a stale one is answered 409 with the stored moment in "data" and
// nothing written, and a deleted moment is a 404.
func TestUpdateTranscriptMomentVersionOverHTTP(t *testing.T) {
	gin.SetMode(gin.TestMode)
	const tenantID = "moment-test"

	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = db.Close() })
	if err := database.NewTableCreator().CreateSchema(t.Context(), db); err != nil {
		t.Fatalf("schema creation failed: %v", err)
	}
	logger, err := logging.NewChanneledLogger(&logging.LoggerConfig{
		OutputToFile:    false,
		OutputToConsole: false,
		DefaultLevel:    slog.LevelError,
		ChannelLevels:   make(map[logging.Channel]slog.Level),
		TimestampFormat: time.RFC3339,
	})
	if err != nil {
		t.Fatal(err)
	}
	cacheManager := manager.NewManager(logger)
	cacheManager.InitializeTenant(tenantID)
	tenantCtx := &tenant.Context{
		TenantID:     tenantID,
		Config:       &tenant.Config{TenantID: tenantID},
		Database:     &tenant.Database{Conn: db, TenantID: tenantID},
		CacheManager: cacheManager,
		Logger:       logger,
	}

	words := `[["one",0,900,0.9],["two",1000,1900,0.9],["three",2000,2900,0.9],["four",3000,3900,0.9],["five",4000,4900,0.9],["six",5000,5900,0.9]]`
	transcriptID, err := tenantCtx.TranscriptRepo().Store(tenantID, &transcript.Transcript{
		ResourceID:      "video-1",
		BunnyGUID:       "guid-1",
		AAITranscriptID: "aai-1",
		WordCount:       6,
		ChunkSize:       6,
		SentencesJSON:   json.RawMessage(`[[0,5,0,5900]]`),
		ParagraphsJSON:  json.RawMessage(`[[0,5,0,5900]]`),
	}, []transcript.WordChunk{{ChunkIndex: 0, FirstWord: 0, WordsJSON: json.RawMessage(words)}})
	if err != nil {
		t.Fatal(err)
	}

	service := services.NewTranscriptService(logger)
	transcriptHandlers := NewTranscriptHandlers(service, logger)
	router := gin.New()
	router.Use(func(c *gin.Context) { c.Set("tenant", tenantCtx) })
	router.POST("/transcripts/:id/moments", transcriptHandlers.HandleCreateTranscriptMoment)
	router.PUT("/transcript-moments/:mid", transcriptHandlers.HandleUpdateTranscriptMoment)
	router.DELETE("/transcript-moments/:mid", transcriptHandlers.HandleDeleteTranscriptMoment)

	call := func(method, path, body string) (int, map[string]any) {
		t.Helper()
		request := httptest.NewRequest(method, path, strings.NewReader(body))
		request.Header.Set("Content-Type", "application/json")
		recorder := httptest.NewRecorder()
		router.ServeHTTP(recorder, request)
		var answer map[string]any
		if err := json.Unmarshal(recorder.Body.Bytes(), &answer); err != nil {
			t.Fatalf("%s %s: unreadable answer %q", method, path, recorder.Body.String())
		}
		return recorder.Code, answer
	}

	// A create takes no version and answers the moment at version 1.
	status, created := call(http.MethodPost, "/transcripts/"+transcriptID+"/moments", `{"label":"","startWord":1,"endWord":4,"spans":[]}`)
	if status != http.StatusOK || created["version"] != float64(1) {
		t.Fatalf("create = %d %v", status, created)
	}
	path := "/transcript-moments/" + created["id"].(string)

	status, answer := call(http.MethodPut, path, `{"label":"","startWord":1,"endWord":4,"spans":[]}`)
	if status != http.StatusBadRequest || answer["error"] != "version is required: reload the transcript" {
		t.Fatalf("update without a version = %d %v", status, answer)
	}
	status, answer = call(http.MethodPut, path, `{"label":"","startWord":1,"endWord":4,"spans":[],"version":0}`)
	if status != http.StatusBadRequest {
		t.Fatalf("update with version 0 = %d %v", status, answer)
	}

	status, answer = call(http.MethodPut, path, `{"label":"","startWord":1,"endWord":4,"spans":[{"type":"quote","startWord":3,"endWord":4}],"version":1}`)
	if status != http.StatusOK || answer["version"] != float64(2) || len(answer["spans"].([]any)) != 1 {
		t.Fatalf("update with the current version = %d %v", status, answer)
	}

	// A second tab still at version 1. Its input no longer fits (the stop moved
	// in past the stored quote), and it still gets the conflict, not a 400.
	status, answer = call(http.MethodPut, path, `{"label":"Stale","startWord":1,"endWord":2,"spans":[],"version":1}`)
	if status != http.StatusConflict || answer["error"] != "version_conflict" {
		t.Fatalf("stale update = %d %v", status, answer)
	}
	current, ok := answer["data"].(map[string]any)
	if !ok || current["version"] != float64(2) || current["label"] != "Moment 1" || current["id"] != created["id"] || len(current["spans"].([]any)) != 1 {
		t.Fatalf("conflict data = %v", answer["data"])
	}
	stored, err := service.ResolveMoment(tenantCtx, created["id"].(string), nil, nil)
	if err != nil || stored.Version != 2 || stored.Label != "Moment 1" || stored.EndWord != 4 {
		t.Fatalf("stored moment after the stale update: %+v, %v", stored, err)
	}

	if status, answer = call(http.MethodDelete, path, ""); status != http.StatusOK {
		t.Fatalf("delete = %d %v", status, answer)
	}
	status, answer = call(http.MethodPut, path, `{"label":"","startWord":1,"endWord":4,"spans":[],"version":2}`)
	if status != http.StatusNotFound || answer["error"] != "moment not found" {
		t.Fatalf("update of a deleted moment = %d %v", status, answer)
	}
	if status, answer = call(http.MethodDelete, path, ""); status != http.StatusNotFound {
		t.Fatalf("second delete = %d %v", status, answer)
	}
}
