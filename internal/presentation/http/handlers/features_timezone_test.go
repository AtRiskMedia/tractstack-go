package handlers

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
)

func calendarConnectedEnv() map[string]any {
	env := devLikeEnv()
	env["GOOGLE_CALENDAR_ID"] = "cal@example.com"
	env["GOOGLE_REFRESH_TOKEN"] = "calendar-refresh"
	return env
}

func storedTimezone(site *featuresTestSite) any {
	scheduling, _ := site.readJSON("brand.json")["SCHEDULING"].(map[string]any)
	return scheduling["timezone"]
}

// Switching Bookings on with no stored time zone needs one in the request: without it,
// or with one that does not load, nothing is stored (400); with it, the zone is stored in
// SCHEDULING and Bookings is on. Missing modules are refused first, storing nothing.
func TestEnableBookingsAsksForTimezone(t *testing.T) {
	noCalendar := newFeaturesTestSite(t, devLikeEnv(), map[string]any{"ADMIN_EMAIL": "a@example.com", "ADMIN_EMAIL_NAME": "Site"})
	recorder := noCalendar.do(http.MethodPut, "/config/features", `{"feature":"bookings","enabled":true,"timezone":"America/Toronto"}`)
	if recorder.Code != http.StatusBadRequest || storedTimezone(noCalendar) != nil {
		t.Errorf("without Calendar: %d %s, zone %v; want 400 and nothing stored", recorder.Code, recorder.Body.String(), storedTimezone(noCalendar))
	}

	site := newFeaturesTestSite(t, calendarConnectedEnv(), map[string]any{"ADMIN_EMAIL": "a@example.com", "ADMIN_EMAIL_NAME": "Site"})
	for name, body := range map[string]string{
		"no zone":      `{"feature":"bookings","enabled":true}`,
		"blank zone":   `{"feature":"bookings","enabled":true,"timezone":" "}`,
		"unknown zone": `{"feature":"bookings","enabled":true,"timezone":"Not/AZone"}`,
	} {
		recorder := site.do(http.MethodPut, "/config/features", body)
		if recorder.Code != http.StatusBadRequest {
			t.Errorf("%s: %d %s, want 400", name, recorder.Code, recorder.Body.String())
		}
	}
	if site.readJSON("env.json")["ENABLE_BOOKINGS"] == true || storedTimezone(site) != nil {
		t.Fatalf("a refused switch stored something: env %v, zone %v", site.readJSON("env.json")["ENABLE_BOOKINGS"], storedTimezone(site))
	}
	bookings := featureByID(t, site.features(), tenant.FeatureBookings)
	if len(bookings.MissingSettings) != 1 || bookings.MissingSettings[0] != tenant.SettingTimezone {
		t.Errorf("missing settings = %v, want the time zone", bookings.MissingSettings)
	}

	recorder = site.do(http.MethodPut, "/config/features", `{"feature":"bookings","enabled":true,"timezone":"America/Toronto","businessHours":{"monday":{"start":"09:00","end":"17:00"}}}`)
	if recorder.Code != http.StatusOK {
		t.Fatalf("with a zone: %d %s", recorder.Code, recorder.Body.String())
	}
	if got := featureByID(t, decodeFeatures(t, recorder), tenant.FeatureBookings); !got.Enabled || len(got.MissingSettings) != 0 {
		t.Errorf("after enabling: %+v", got)
	}
	if storedTimezone(site) != "America/Toronto" || site.readJSON("env.json")["ENABLE_BOOKINGS"] != true {
		t.Errorf("stored zone %v, switch %v", storedTimezone(site), site.readJSON("env.json")["ENABLE_BOOKINGS"])
	}

	// A stored zone is kept: the switch does not change it (the Schedule tab does).
	site.do(http.MethodPut, "/config/features", `{"feature":"bookings","enabled":false}`)
	recorder = site.do(http.MethodPut, "/config/features", `{"feature":"bookings","enabled":true,"timezone":"Europe/Paris"}`)
	if recorder.Code != http.StatusOK || storedTimezone(site) != "America/Toronto" {
		t.Errorf("re-enabling: %d, zone %v; want 200 and the stored zone kept", recorder.Code, storedTimezone(site))
	}
}

// A switch stored on in env.json with no time zone leaves Bookings off, reported as a
// missing setting, and the public flag is off.
func TestBookingsSwitchedOnWithoutTimezoneIsOff(t *testing.T) {
	env := calendarConnectedEnv()
	env["ENABLE_BOOKINGS"] = true
	site := newFeaturesTestSite(t, env, map[string]any{"ADMIN_EMAIL": "a@example.com", "ADMIN_EMAIL_NAME": "Site"})

	bookings := featureByID(t, site.features(), tenant.FeatureBookings)
	if !bookings.SwitchOn || bookings.Enabled || len(bookings.Missing) != 0 || len(bookings.MissingSettings) != 1 {
		t.Errorf("bookings = %+v, want switched on, off, missing only the time zone", bookings)
	}
	recorder := site.do(http.MethodGet, "/config/brand", "")
	var brand map[string]any
	if err := json.Unmarshal(recorder.Body.Bytes(), &brand); err != nil {
		t.Fatalf("GET /config/brand = %d: %v", recorder.Code, err)
	}
	if brand["FEATURE_BOOKINGS"] != false {
		t.Errorf("FEATURE_BOOKINGS = %v, want false", brand["FEATURE_BOOKINGS"])
	}
}

// Bookings with no open day takes no booking, so switching it on needs one. A site that
// was switched on before that was asked stays on, and says what it lacks.
func TestEnableBookingsAsksForOpeningHours(t *testing.T) {
	site := newFeaturesTestSite(t, calendarConnectedEnv(), devLikeBrand())
	storedHours := func() any {
		scheduling, _ := site.readJSON("brand.json")["SCHEDULING"].(map[string]any)
		return scheduling["businessHours"]
	}
	for name, hours := range map[string]string{
		"none":           ``,
		"empty":          `,"businessHours":{}`,
		"unknown day":    `,"businessHours":{"someday":{"start":"09:00","end":"17:00"}}`,
		"closes early":   `,"businessHours":{"monday":{"start":"17:00","end":"09:00"}}`,
		"not a time":     `,"businessHours":{"monday":{"start":"nine","end":"17:00"}}`,
		"one bad of two": `,"businessHours":{"monday":{"start":"09:00","end":"17:00"},"friday":{"start":"","end":""}}`,
	} {
		recorder := site.do(http.MethodPut, "/config/features", `{"feature":"bookings","enabled":true`+hours+`}`)
		if recorder.Code != http.StatusBadRequest {
			t.Errorf("%s: %d %s, want 400", name, recorder.Code, recorder.Body.String())
		}
	}
	if storedHours() != nil || site.readJSON("env.json")["ENABLE_BOOKINGS"] == true {
		t.Fatalf("a refused switch stored something: %v", storedHours())
	}

	recorder := site.do(http.MethodPut, "/config/features", `{"feature":"bookings","enabled":true,"businessHours":{"tuesday":{"start":"10:00","end":"16:00"}}}`)
	if recorder.Code != http.StatusOK {
		t.Fatalf("with hours: %d %s", recorder.Code, recorder.Body.String())
	}
	if got := featureByID(t, decodeFeatures(t, recorder), tenant.FeatureBookings); !got.Enabled || len(got.UnusableWithout) != 0 {
		t.Errorf("after enabling: %+v", got)
	}
	// Stored hours are kept: the switch does not change them.
	site.do(http.MethodPut, "/config/features", `{"feature":"bookings","enabled":true,"businessHours":{"sunday":{"start":"10:00","end":"16:00"}}}`)
	if hours, _ := storedHours().(map[string]any); len(hours) != 1 || hours["tuesday"] == nil {
		t.Errorf("stored hours = %v, want tuesday only", hours)
	}
}

func TestBookingsOnWithoutHoursStaysOn(t *testing.T) {
	env := calendarConnectedEnv()
	env["ENABLE_BOOKINGS"] = true
	site := newFeaturesTestSite(t, env, devLikeBrand())
	bookings := featureByID(t, site.features(), tenant.FeatureBookings)
	if !bookings.Enabled || len(bookings.UnusableWithout) != 1 || bookings.UnusableWithout[0] != tenant.SettingOpeningHours {
		t.Errorf("bookings = %+v, want on and lacking opening hours", bookings)
	}
}
