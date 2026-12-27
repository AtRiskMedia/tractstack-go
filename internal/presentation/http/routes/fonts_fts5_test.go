//go:build fts5

package routes

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

// The font choice has one writer. A save that echoes the brand settings, as moving the
// home page does, neither loses it nor brings an old one back.
func TestFontChoiceHasOneWriter(t *testing.T) {
	site := newDraftsSite(t)
	for _, route := range []struct{ method, path string }{
		{http.MethodPut, "/api/v1/config/fonts"}, {http.MethodGet, "/api/v1/config/fonts/find"}, {http.MethodPost, "/api/v1/config/fonts/install"},
		{http.MethodPost, "/api/v1/config/fonts/upload"}, {http.MethodDelete, "/api/v1/config/fonts/x"},
	} {
		if recorder := site.send(route.method, route.path, `{"pair":"anton-epilogue"}`, false); recorder.Code != http.StatusUnauthorized {
			t.Errorf("%s %s signed out = %d", route.method, route.path, recorder.Code)
		}
	}
	admin := site.token
	insertAdmin(t, site.db, "an-editor", "editor", false)
	site.token = signAdminToken(t, routesTestJWTSecret, "default", "an-editor", "editor", false)
	site.must(http.MethodPut, "/api/v1/config/fonts", `{"pair":"anton-epilogue"}`, http.StatusForbidden)
	editor := site.token
	site.token = admin

	stale := site.must(http.MethodGet, "/api/v1/config/brand/full", "", http.StatusOK).Body.String()
	site.must(http.MethodPut, "/api/v1/config/fonts", `{"pair":"anton-epilogue"}`, http.StatusOK)
	site.token = editor
	site.must(http.MethodPut, "/api/v1/config/brand", stale, http.StatusOK)
	var brand struct {
		Fonts struct {
			Pair string `json:"pair"`
		} `json:"BRAND_FONTS"`
	}
	if err := json.Unmarshal(site.send(http.MethodGet, "/api/v1/config/brand", "", false).Body.Bytes(), &brand); err != nil || brand.Fonts.Pair != "anton-epilogue" {
		t.Errorf("after a save that knew no fonts: %+v, %v", brand, err)
	}
	site.token = admin
	chosen := site.must(http.MethodGet, "/api/v1/config/brand/full", "", http.StatusOK).Body.String()
	site.must(http.MethodPut, "/api/v1/config/fonts", `{}`, http.StatusOK)
	site.must(http.MethodPut, "/api/v1/config/brand", chosen, http.StatusOK)
	if public := site.send(http.MethodGet, "/api/v1/config/brand", "", false).Body.String(); strings.Contains(public, "BRAND_FONTS") {
		t.Errorf("an old choice came back: %s", public)
	}

	if recorder := site.send(http.MethodGet, "/api/v1/config/fonts", "", false); recorder.Code != http.StatusOK || !strings.Contains(recorder.Body.String(), `"canAdd":true`) {
		t.Errorf("the choices = %d", recorder.Code)
	}
}
