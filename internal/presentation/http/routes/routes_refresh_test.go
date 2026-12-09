package routes

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// The editor's save renews the session straight from the browser, so the refresh
// renews only the session cookie and its answer carries no token.
func TestRefreshRenewsCookieWithoutBodyToken(t *testing.T) {
	site := newRoutesTestSite(t, allConnectedEnv())
	refresh := func(setup func(*http.Request)) *httptest.ResponseRecorder {
		request := httptest.NewRequest(http.MethodPost, "/api/v1/auth/refresh", strings.NewReader("{}"))
		request.Header.Set("Content-Type", "application/json")
		setup(request)
		recorder := httptest.NewRecorder()
		site.router.ServeHTTP(recorder, request)
		return recorder
	}

	recorder := refresh(func(r *http.Request) {
		r.AddCookie(&http.Cookie{Name: loginCookieName("default"), Value: site.token})
	})
	if recorder.Code != http.StatusOK {
		t.Fatalf("refresh with the session cookie = %d %s, want 200", recorder.Code, recorder.Body.String())
	}
	var body map[string]any
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if _, ok := body["token"]; ok {
		t.Errorf("refresh answer carries a token: %v", body)
	}
	if body["role"] != "admin" {
		t.Errorf("refresh role = %v, want admin", body["role"])
	}
	var renewed *http.Cookie
	for _, c := range recorder.Result().Cookies() {
		if c.Name == loginCookieName("default") {
			renewed = c
		}
	}
	if renewed == nil || renewed.Value == "" || renewed.MaxAge != 86400 || !renewed.HttpOnly {
		t.Fatalf("refresh did not renew the session cookie: %+v", renewed)
	}

	recorder = refresh(func(r *http.Request) { r.Header.Set("Authorization", "Bearer "+site.token) })
	if recorder.Code != http.StatusUnauthorized {
		t.Errorf("refresh with only a bearer token = %d, want 401", recorder.Code)
	}
	recorder = refresh(func(*http.Request) {})
	if recorder.Code != http.StatusUnauthorized {
		t.Errorf("refresh signed out = %d, want 401", recorder.Code)
	}
}
