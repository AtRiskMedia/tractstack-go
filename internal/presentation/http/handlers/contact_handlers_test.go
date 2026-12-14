package handlers

import (
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/AtRiskMedia/tractstack-go/internal/application/services"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/caching/types"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
	"github.com/gin-gonic/gin"
)

func TestValidContactMessage(t *testing.T) {
	good := contactMessage{Name: " Ada ", Email: " ada@example.com ", Message: " Hello <b>there</b> "}
	got, err := validContactMessage(good)
	if err != nil {
		t.Fatalf("valid message refused: %v", err)
	}
	if got.Name != "Ada" || got.Email != "ada@example.com" || got.Message != "Hello <b>there</b>" {
		t.Errorf("fields not trimmed: %+v", got)
	}

	bad := map[string]contactMessage{
		"empty name":         {Name: " ", Email: "a@example.com", Message: "hi"},
		"long name":          {Name: strings.Repeat("a", contactNameMax+1), Email: "a@example.com", Message: "hi"},
		"newline in name":    {Name: "Ada\r\nBcc: x@example.com", Email: "a@example.com", Message: "hi"},
		"bad email":          {Name: "Ada", Email: "not-an-email", Message: "hi"},
		"display-name email": {Name: "Ada", Email: "Ada <a@example.com>", Message: "hi"},
		"long email":         {Name: "Ada", Email: strings.Repeat("a", contactEmailMax) + "@example.com", Message: "hi"},
		"empty message":      {Name: "Ada", Email: "a@example.com", Message: "  "},
		"long message":       {Name: "Ada", Email: "a@example.com", Message: strings.Repeat("a", contactMessageMax+1)},
		"invalid utf-8":      {Name: "Ada", Email: "a@example.com", Message: "hi \xff"},
	}
	for name, m := range bad {
		_, err := validContactMessage(m)
		if err == nil {
			t.Errorf("%s: accepted", name)
			continue
		}
		if strings.Contains(err.Error(), "example.com") {
			t.Errorf("%s: error reflects the input: %q", name, err)
		}
	}
}

func TestContactLimiterCountsEveryRequest(t *testing.T) {
	limiter := newAttemptLimiter(5, contactLimiter.window, 10)
	for i := 0; i < 5; i++ {
		if ok, _ := limiter.Check("t", "203.0.113.9", ""); !ok {
			t.Fatalf("request %d refused", i+1)
		}
		limiter.Fail("t", "203.0.113.9", "")
	}
	if ok, _ := limiter.Check("t", "203.0.113.9", ""); ok {
		t.Error("sixth request allowed")
	}
	if ok, _ := limiter.Check("t", "198.51.100.7", ""); !ok {
		t.Error("another address shares the limit")
	}
}

func TestContactAddressKeysIPv6By64(t *testing.T) {
	cases := map[string]string{
		"203.0.113.9":             "203.0.113.9",
		"2001:db8:1:2:aaaa::1":    "2001:db8:1:2::/64",
		"2001:db8:1:2:ffff:1:2:3": "2001:db8:1:2::/64",
		"2001:db8:1:3::1":         "2001:db8:1:3::/64",
		"::ffff:203.0.113.9":      "::ffff:203.0.113.9",
		"not an address":          "not an address",
	}
	for in, want := range cases {
		if got := contactAddress(in); got != want {
			t.Errorf("contactAddress(%q) = %q, want %q", in, got, want)
		}
	}
}

// Once a site has sent its hourly cap of messages, each from its own address, a new
// address is refused too; requests that send nothing (a filled trap field) do not use
// up the site's cap.
func TestContactSiteCap(t *testing.T) {
	gin.SetMode(gin.TestMode)
	tenantCtx := &tenant.Context{TenantID: "contact-site-cap", Config: &tenant.Config{
		ResendAPIKey: "re_test",
		BrandConfig:  &types.BrandConfig{AdminEmail: "admin@example.com", AdminEmailName: "Admin"},
	}}
	router := gin.New()
	if err := router.SetTrustedProxies(nil); err != nil {
		t.Fatal(err)
	}
	router.POST("/contact", func(c *gin.Context) { c.Set("tenant", tenantCtx) }, (&VisitHandlers{authService: &services.AuthService{}}).PostContactMessage)
	post := func(remote, body string) int {
		request := httptest.NewRequest(http.MethodPost, "/contact", strings.NewReader(body))
		request.Header.Set("Content-Type", "application/json")
		request.RemoteAddr = remote
		recorder := httptest.NewRecorder()
		router.ServeHTTP(recorder, request)
		return recorder.Code
	}
	trap := `{"name":"Bot","email":"bot@example.com","message":"hi","website":"x"}`
	for i := 0; i < 30; i++ {
		if code := post("198.51.100."+strconv.Itoa(i+1)+":1", trap); code != http.StatusOK {
			t.Fatalf("trap request %d = %d", i, code)
		}
	}
	if ok, _ := contactSiteLimiter.Check(tenantCtx.TenantID, "", ""); !ok {
		t.Fatal("trap requests used up the site cap")
	}
	// No email worker here, so each valid message answers 503 after it is counted.
	valid := `{"name":"Ada","email":"ada@example.com","message":"hi"}`
	for i := 0; i < contactSiteLimiter.limit; i++ {
		if code := post("192.0.2."+strconv.Itoa(i+1)+":1", valid); code != http.StatusServiceUnavailable {
			t.Fatalf("message %d = %d", i, code)
		}
	}
	if code := post("203.0.113.77:1", trap); code != http.StatusTooManyRequests {
		t.Errorf("new address after the site cap = %d, want 429", code)
	}
	other := &tenant.Context{TenantID: "contact-site-cap-other", Config: tenantCtx.Config}
	if ok, _ := contactSiteLimiter.Check(other.TenantID, "", ""); !ok {
		t.Error("another site shares the cap")
	}
}

// Addresses in one IPv6 /64 share the per-address limit.
func TestContactLimitSharesIPv6Prefix(t *testing.T) {
	gin.SetMode(gin.TestMode)
	tenantCtx := &tenant.Context{TenantID: "contact-v6", Config: &tenant.Config{
		ResendAPIKey: "re_test",
		BrandConfig:  &types.BrandConfig{AdminEmail: "admin@example.com", AdminEmailName: "Admin"},
	}}
	router := gin.New()
	if err := router.SetTrustedProxies(nil); err != nil {
		t.Fatal(err)
	}
	router.POST("/contact", func(c *gin.Context) { c.Set("tenant", tenantCtx) }, (&VisitHandlers{}).PostContactMessage)
	trap := `{"name":"Bot","email":"bot@example.com","message":"hi","website":"x"}`
	codes := []int{}
	for i := 1; i <= 6; i++ {
		request := httptest.NewRequest(http.MethodPost, "/contact", strings.NewReader(trap))
		request.Header.Set("Content-Type", "application/json")
		request.RemoteAddr = "[2001:db8:5:6::" + strconv.Itoa(i) + "]:1"
		recorder := httptest.NewRecorder()
		router.ServeHTTP(recorder, request)
		codes = append(codes, recorder.Code)
	}
	if codes[4] != http.StatusOK || codes[5] != http.StatusTooManyRequests {
		t.Errorf("codes = %v, want five 200s then 429", codes)
	}
}
