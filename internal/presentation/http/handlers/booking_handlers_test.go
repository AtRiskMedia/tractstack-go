package handlers

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/application/services"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/caching/types"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/security"
	"github.com/gin-gonic/gin"
)

// The public availability carries only start and end per busy interval: no ids, lead
// ids, order ids, Meet links or errors.
func TestAvailabilityProjectsIntervals(t *testing.T) {
	start := time.Date(2030, 1, 7, 10, 0, 0, 0, time.UTC)
	ranges := []services.TimeRange{
		{Start: start, End: start.Add(30 * time.Minute)},
		{Start: start.Add(time.Hour), End: start.Add(90 * time.Minute)},
		{Start: start.Add(3 * time.Hour), End: start.Add(4 * time.Hour)},
	}
	raw, err := json.Marshal(availabilityResponse(ranges, types.Scheduling{Timezone: "UTC"}))
	if err != nil {
		t.Fatal(err)
	}
	var body struct {
		Bookings []map[string]any `json:"bookings"`
	}
	if err := json.Unmarshal(raw, &body); err != nil {
		t.Fatal(err)
	}
	if len(body.Bookings) != 3 {
		t.Fatalf("%d entries, want 3", len(body.Bookings))
	}
	for i, entry := range body.Bookings {
		if len(entry) != 2 || entry["startTime"] == nil || entry["endTime"] == nil {
			t.Errorf("entry %d = %v, want only startTime and endTime", i, entry)
		}
	}
	for _, key := range []string{`"id"`, `"leadId"`, `"googleMeetURL"`, `"shopifyOrderId"`, `"googleLastError"`} {
		if bytes.Contains(raw, []byte(key)) {
			t.Errorf("response carries %s: %s", key, raw)
		}
	}
}

// bookings, businessHours and unavailableHours are never null, which the calendar cannot read.
func TestAvailabilityNeverNull(t *testing.T) {
	raw, err := json.Marshal(availabilityResponse(nil, types.Scheduling{}))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"bookings":[]`, `"businessHours":{}`, `"unavailableHours":[]`} {
		if !strings.Contains(string(raw), want) {
			t.Errorf("response %s lacks %s", raw, want)
		}
	}
}

// The free confirm answers 404 for no booking, 403 without the hold secret and for one
// that needs payment, 409 for one no longer pending and 200 once; a malformed trace id is
// refused before the service. Release answers 403 without the secret and 200 with it or
// for a hold already gone; release and cancel refuse a malformed trace id with 400.
func TestBookingHandlersConfirmStatusCodes(t *testing.T) {
	site := newVisitTestSite(t)
	db := site.tenantCtx.Database.Conn
	for _, ddl := range []string{
		`CREATE TABLE resources (id TEXT PRIMARY KEY, title TEXT NOT NULL, slug TEXT NOT NULL UNIQUE, category_slug TEXT, oneliner TEXT NOT NULL, options_payload TEXT NOT NULL, action_lisp TEXT)`,
		`CREATE TABLE bookings (id TEXT PRIMARY KEY, resource_ids TEXT NOT NULL, lead_id TEXT REFERENCES leads(id), start_time TIMESTAMP NOT NULL, end_time TIMESTAMP NOT NULL, status TEXT NOT NULL, shopify_order_id TEXT, appointment_mode TEXT NOT NULL DEFAULT 'IN_PERSON', google_event_id TEXT, google_meet_url TEXT, google_sync_status TEXT NOT NULL DEFAULT 'NOT_SYNCED', google_last_error TEXT, confirmation_email_sent INTEGER NOT NULL DEFAULT 0, link_added_email_sent INTEGER NOT NULL DEFAULT 0, created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP)`,
		`CREATE TABLE booking_holds (booking_id TEXT PRIMARY KEY, secret_hash TEXT NOT NULL, created_at TIMESTAMP NOT NULL)`,
		`INSERT INTO resources (id, title, slug, category_slug, oneliner, options_payload) VALUES ('free', 'Free', 'free', 'service', '', '{"bookingLengthMinutes":30}'), ('paid', 'Paid', 'paid', 'service', '', '{"gid":"gid://shopify/Product/1","bookingLengthMinutes":30}')`,
	} {
		if _, err := db.Exec(ddl); err != nil {
			t.Fatal(err)
		}
	}
	freeID, paidID, missingID, releaseID := security.GenerateULID(), security.GenerateULID(), security.GenerateULID(), security.GenerateULID()
	const secret = "handler-test-secret"
	sum := sha256.Sum256([]byte(secret))
	start := time.Now().UTC().Add(48 * time.Hour)
	for id, resources := range map[string]string{freeID: `["free"]`, paidID: `["paid"]`, releaseID: `["free"]`} {
		if _, err := db.Exec(`INSERT INTO bookings (id, resource_ids, lead_id, start_time, end_time, status, created_at) VALUES (?, ?, 'lead-a', ?, ?, 'PENDING', ?)`,
			id, resources, start, start.Add(30*time.Minute), time.Now().UTC()); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(`INSERT INTO booking_holds (booking_id, secret_hash, created_at) VALUES (?, ?, ?)`, id, hex.EncodeToString(sum[:]), time.Now().UTC()); err != nil {
			t.Fatal(err)
		}
		start = start.Add(time.Hour)
	}

	logger := site.tenantCtx.Logger
	bookingService := services.NewBookingService(logger, services.NewResourceService(logger, nil, nil), nil, services.NewGoogleCalendarService(logger, nil, nil))
	h := NewBookingHandlers(bookingService, logger)
	router := gin.New()
	router.Use(func(c *gin.Context) { c.Set("tenant", site.tenantCtx); c.Next() })
	router.POST("/api/v1/bookings/confirm", h.HandleConfirmBooking)
	router.DELETE("/api/v1/bookings/hold/:traceId", h.HandleReleaseHold)
	router.POST("/api/v1/bookings/:traceId/cancel", h.HandleCancelBooking)

	send := func(method, path, body string) int {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		return w.Code
	}
	confirm := func(traceID, holdSecret string) int {
		return send(http.MethodPost, "/api/v1/bookings/confirm", `{"traceId":"`+traceID+`","holdSecret":"`+holdSecret+`"}`)
	}

	for _, c := range []struct {
		name, traceID, secret string
		want                  int
	}{
		{"malformed", "not-a-ulid", secret, http.StatusBadRequest},
		{"unknown", missingID, secret, http.StatusNotFound},
		{"no secret", freeID, "", http.StatusForbidden},
		{"wrong secret", freeID, "wrong", http.StatusForbidden},
		{"needs payment", paidID, secret, http.StatusForbidden},
		{"free", freeID, secret, http.StatusOK},
		{"again", freeID, secret, http.StatusConflict},
	} {
		if got := confirm(c.traceID, c.secret); got != c.want {
			t.Errorf("confirm %s: %d, want %d", c.name, got, c.want)
		}
	}

	release := "/api/v1/bookings/hold/" + releaseID
	if got := send(http.MethodDelete, release, ""); got != http.StatusForbidden {
		t.Errorf("release without a body: %d, want 403", got)
	}
	if got := send(http.MethodDelete, release, `{"holdSecret":"wrong"}`); got != http.StatusForbidden {
		t.Errorf("release with a wrong secret: %d, want 403", got)
	}
	if got := send(http.MethodDelete, release, `{"holdSecret":"`+secret+`"}`); got != http.StatusOK {
		t.Errorf("release with the secret: %d, want 200", got)
	}
	if got := send(http.MethodDelete, release, ""); got != http.StatusOK {
		t.Errorf("release of a gone hold: %d, want 200", got)
	}
	if got := send(http.MethodDelete, "/api/v1/bookings/hold/..", ""); got != http.StatusBadRequest {
		t.Errorf("release of ..: %d, want 400", got)
	}
	if got := send(http.MethodDelete, "/api/v1/bookings/hold/"+strings.ToLower(missingID), ""); got != http.StatusBadRequest {
		t.Errorf("release of a lower-case id: %d, want 400", got)
	}
	if got := send(http.MethodPost, "/api/v1/bookings/x/cancel", ""); got != http.StatusBadRequest {
		t.Errorf("cancel of x: %d, want 400", got)
	}
}
