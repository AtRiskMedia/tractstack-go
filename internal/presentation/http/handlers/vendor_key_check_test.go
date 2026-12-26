package handlers

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// vendorKeyServer answers a key check as Resend (GET /domains) and AssemblyAI (GET
// /v2/transcript) do. A key holding "wrong" is refused, "sending" is a Resend key that
// may only send, "inactive" a suspended one and "broken" gets a server error.
func vendorKeyServer(t *testing.T) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key := r.Header.Get("Authorization")
		answer := func(status int, body string) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(status)
			_, _ = w.Write([]byte(body))
		}
		if strings.Contains(key, "broken") {
			answer(http.StatusInternalServerError, `{}`)
			return
		}
		switch r.URL.Path {
		case "/domains":
			switch {
			case !strings.HasPrefix(key, "Bearer "):
				answer(http.StatusUnauthorized, `{"name":"missing_api_key"}`)
			case strings.Contains(key, "wrong"):
				answer(http.StatusBadRequest, `{"name":"validation_error","message":"API key is invalid"}`)
			case strings.Contains(key, "sending"):
				answer(http.StatusUnauthorized, `{"name":"restricted_api_key","message":"This API key is restricted to only send emails"}`)
			case strings.Contains(key, "inactive"):
				answer(http.StatusForbidden, `{"name":"invalid_api_key"}`)
			default:
				answer(http.StatusOK, `{"data":[]}`)
			}
		case "/v2/transcript":
			if strings.Contains(key, "wrong") || strings.HasPrefix(key, "Bearer") {
				answer(http.StatusUnauthorized, `{"error":"Authentication error, API token missing/invalid"}`)
				return
			}
			answer(http.StatusOK, `{"transcripts":[]}`)
		default:
			answer(http.StatusNotFound, `{}`)
		}
	}))
	t.Cleanup(server.Close)
	return server
}

func TestVendorKeysAreCheckedBeforeTheyAreStored(t *testing.T) {
	for _, tc := range []struct {
		field, key string
		status     int
		message    string
	}{
		{"RESEND_API_KEY", "re_good", http.StatusOK, ""},
		{"RESEND_API_KEY", "re_sending", http.StatusOK, ""},
		{"RESEND_API_KEY", "re_wrong", http.StatusBadRequest, "Resend did not accept this key"},
		{"RESEND_API_KEY", "re_inactive", http.StatusBadRequest, "Resend did not accept this key"},
		{"RESEND_API_KEY", "re_broken", http.StatusBadGateway, "Could not reach Resend"},
		{"AAI_API_KEY", " aai_good ", http.StatusOK, ""},
		{"AAI_API_KEY", "aai_wrong", http.StatusBadRequest, "AssemblyAI did not accept this key"},
		{"AAI_API_KEY", "aai_broken", http.StatusBadGateway, "Could not reach AssemblyAI"},
	} {
		site := newFeaturesTestSite(t, devLikeEnv(), devLikeBrand())
		before := site.readJSON("env.json")[tc.field]
		recorder := site.do(http.MethodPut, "/config/advanced", `{"`+advancedRequestKey(tc.field)+`":"`+tc.key+`","SHOPIFY_API_VERSION":"2026-07"}`)
		if recorder.Code != tc.status || !strings.Contains(recorder.Body.String(), tc.message) {
			t.Errorf("%s %q = %d %s, want %d %q", tc.field, tc.key, recorder.Code, recorder.Body.String(), tc.status, tc.message)
			continue
		}
		env := site.readJSON("env.json")
		if tc.status == http.StatusOK {
			if env[tc.field] != strings.TrimSpace(tc.key) {
				t.Errorf("%s stored %v", tc.field, env[tc.field])
			}
		} else if env[tc.field] != before || env["SHOPIFY_API_VERSION"] == "2026-07" {
			t.Errorf("%s %q was refused, but something was saved", tc.field, tc.key)
		}
	}
}

func TestVendorKeyCheckWhenTheVendorIsUnreachable(t *testing.T) {
	site := newFeaturesTestSite(t, devLikeEnv(), devLikeBrand())
	site.vendors.Close()
	recorder := site.do(http.MethodPut, "/config/advanced", `{"RESEND_API_KEY":"re_good"}`)
	if recorder.Code != http.StatusBadGateway || site.readJSON("env.json")["RESEND_API_KEY"] != "re_key" {
		t.Fatalf("an uncheckable key = %d: %s", recorder.Code, recorder.Body.String())
	}
}

// advancedRequestKey is the name a stored key has in the request.
func advancedRequestKey(field string) string {
	if field == "AAI_API_KEY" {
		return "aai_api_key"
	}
	return field
}
