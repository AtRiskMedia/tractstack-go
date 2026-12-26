package handlers

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/AtRiskMedia/tractstack-go/internal/application/services"
)

// setupFields reads the two setup fields as StoryKeep is given them: present says
// whether STORYKEEPER_KINDS is in the answer at all.
func setupFields(t *testing.T, site *featuresTestSite) (kinds any, present bool, skipped any) {
	t.Helper()
	recorder := site.do(http.MethodGet, "/config/brand/full", "")
	var brand map[string]any
	if err := json.Unmarshal(recorder.Body.Bytes(), &brand); err != nil {
		t.Fatalf("GET /config/brand/full = %d: %v", recorder.Code, err)
	}
	kinds, present = brand["STORYKEEPER_KINDS"]
	return kinds, present, brand["SETUP_SKIPPED"]
}

// "Never asked" and "chose none" are different answers, and each survives a save that
// says nothing about it.
func TestStorykeeperKindsAreKept(t *testing.T) {
	site, _, _ := brandTestSite(t)
	put := func(body string, want int) {
		t.Helper()
		if recorder := site.do(http.MethodPut, "/config/brand", body); recorder.Code != want {
			t.Fatalf("PUT %s = %d %s, want %d", body, recorder.Code, recorder.Body.String(), want)
		}
	}

	put(`{"SLOGAN":"one"}`, http.StatusOK)
	if _, present, _ := setupFields(t, site); present {
		t.Fatal("a site that was never asked has an answer")
	}

	put(`{"STORYKEEPER_KINDS":[]}`, http.StatusOK)
	put(`{"SLOGAN":"two"}`, http.StatusOK)
	kinds, present, _ := setupFields(t, site)
	if list, ok := kinds.([]any); !present || !ok || len(list) != 0 {
		t.Fatalf("chose none = %v (present %v), want an empty list", kinds, present)
	}

	put(`{"STORYKEEPER_KINDS":["video","store"],"SETUP_SKIPPED":["favicon"]}`, http.StatusOK)
	put(`{"SLOGAN":"three"}`, http.StatusOK)
	kinds, _, skipped := setupFields(t, site)
	if list, _ := kinds.([]any); len(list) != 2 || list[0] != "video" || list[1] != "store" {
		t.Fatalf("kinds = %v", kinds)
	}
	if list, _ := skipped.([]any); len(list) != 1 || list[0] != "favicon" {
		t.Fatalf("skipped = %v", skipped)
	}

	put(`{"STORYKEEPER_KINDS":["website"]}`, http.StatusOK)
	put(`{"STORYKEEPER_KINDS":["website","video","store"]}`, http.StatusOK)
	put(`{"STORYKEEPER_KINDS":["website","website"]}`, http.StatusBadRequest)
	put(`{"STORYKEEPER_KINDS":["podcast"]}`, http.StatusBadRequest)
	put(`{"STORYKEEPER_KINDS":["video","video"]}`, http.StatusBadRequest)
	put(`{"SETUP_SKIPPED":["<b>"]}`, http.StatusBadRequest)

	// Un-skipping the last step empties the list.
	put(`{"SETUP_SKIPPED":[]}`, http.StatusOK)
	if _, _, skipped = setupFields(t, site); skipped != nil {
		t.Fatalf("skipped = %v, want none", skipped)
	}

	// The kinds are an admin's to choose; a step is an editor's to set aside.
	site.principal = &services.AdminPrincipal{Role: "editor", Username: "ed"}
	put(`{"STORYKEEPER_KINDS":["video"]}`, http.StatusForbidden)
	put(`{"SETUP_SKIPPED":["favicon"]}`, http.StatusOK)
}

func TestSetupFieldsAreNotPublic(t *testing.T) {
	site, _, _ := brandTestSite(t)
	site.do(http.MethodPut, "/config/brand", `{"STORYKEEPER_KINDS":["video"],"SETUP_SKIPPED":["favicon"]}`)
	for _, key := range []string{"STORYKEEPER_KINDS", "SETUP_SKIPPED"} {
		if got := brandFlag(t, site, key); got != nil {
			t.Errorf("the public brand config carries %s = %v", key, got)
		}
	}
}

// The first screen asks for no slogan and no footer, and both can be cleared later.
func TestFirstSaveAndClearing(t *testing.T) {
	site := newFeaturesTestSite(t, devLikeEnv(), map[string]any{"ADMIN_EMAIL": "a@example.com", "HOME_SLUG": "hello", "THEME": "light-bold"})
	recorder := site.do(http.MethodPut, "/config/brand", `{"SITE_INIT":true,"OGTITLE":"My Site","ADMIN_EMAIL_NAME":"My Site","STORYKEEPER_KINDS":[]}`)
	if recorder.Code != http.StatusOK {
		t.Fatalf("the first save = %d %s", recorder.Code, recorder.Body.String())
	}
	if brand := site.readJSON("brand.json"); brand["SITE_INIT"] != true || brand["ADMIN_EMAIL"] != "a@example.com" {
		t.Fatalf("after the first save: %v", brand)
	}

	site.do(http.MethodPut, "/config/brand", `{"SLOGAN":"Words","FOOTER":"Feet"}`)
	site.do(http.MethodPut, "/config/brand", `{"FOOTER":""}`)
	if brand := site.readJSON("brand.json"); brand["SLOGAN"] != "Words" || brand["FOOTER"] != "" {
		t.Fatalf("slogan %v, footer %v; want the slogan kept and the footer cleared", brand["SLOGAN"], brand["FOOTER"])
	}
}
