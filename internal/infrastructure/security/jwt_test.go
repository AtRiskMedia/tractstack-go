package security

import (
	"errors"
	"testing"
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/domain/user"
	"github.com/golang-jwt/jwt/v5"
)

// A token signed with an empty key is refused, and an empty secret refuses every token.
func TestValidateJWTRejectsEmptySecret(t *testing.T) {
	claims := jwt.MapClaims{"type": "admin_auth", "role": "admin", "tenantId": "default", "exp": time.Now().Add(time.Hour).Unix()}
	emptyKeyToken, err := jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString([]byte(""))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ValidateJWT(emptyKeyToken, ""); !errors.Is(err, ErrEmptyJWTSecret) {
		t.Errorf("empty-key token with empty secret: err = %v, want ErrEmptyJWTSecret", err)
	}
	if _, err := ValidateJWT(emptyKeyToken, "a-real-secret"); err == nil {
		t.Error("empty-key token accepted with a real secret")
	}

	goodToken, err := jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString([]byte("a-real-secret"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ValidateJWT(goodToken, "a-real-secret"); err != nil {
		t.Errorf("valid token refused: %v", err)
	}
	if _, err := ValidateJWT(goodToken, ""); !errors.Is(err, ErrEmptyJWTSecret) {
		t.Errorf("valid token with empty secret: err = %v, want ErrEmptyJWTSecret", err)
	}
}

func TestGenerateProfileTokenRejectsEmptySecret(t *testing.T) {
	profile := &user.Profile{Fingerprint: "fp", LeadID: "lead", Firstname: "A", Email: "a@example.com"}
	aesKey, err := GenerateSecureKey(32)
	if err != nil {
		t.Fatal(err)
	}
	token, err := GenerateProfileToken(profile, "", aesKey)
	if !errors.Is(err, ErrEmptyJWTSecret) || token != "" {
		t.Errorf("token %q, err %v; want ErrEmptyJWTSecret and no token", token, err)
	}
	if token, err := GenerateProfileToken(profile, "a-real-secret", aesKey); err != nil || token == "" {
		t.Errorf("real secret: token %q, err %v", token, err)
	}
}

func signTestClaims(t *testing.T, claims jwt.MapClaims, secret string) string {
	t.Helper()
	token, err := jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString([]byte(secret))
	if err != nil {
		t.Fatal(err)
	}
	return token
}

// Both profile-token shapes prove their lead: GenerateProfileToken's (no type) and the
// codeword sign-in's (type "profile").
func TestLeadIDFromProfileTokenBothShapes(t *testing.T) {
	const secret = "lead-proof-secret"
	aesKey, err := GenerateSecureKey(64)
	if err != nil {
		t.Fatal(err)
	}
	mapShape, err := GenerateProfileToken(&user.Profile{LeadID: "lead-map", Firstname: "A", Email: "a@example.com"}, secret, aesKey)
	if err != nil {
		t.Fatal(err)
	}
	flatShape := signTestClaims(t, jwt.MapClaims{"leadId": "lead-flat", "email": "a@example.com", "type": "profile", "exp": time.Now().Add(time.Hour).Unix()}, secret)

	for token, want := range map[string]string{mapShape: "lead-map", flatShape: "lead-flat"} {
		if got, err := LeadIDFromProfileToken(token, secret); err != nil || got != want {
			t.Errorf("LeadIDFromProfileToken = %q, %v; want %q", got, err, want)
		}
		if _, err := LeadIDFromProfileToken(token, "other-secret"); err == nil {
			t.Error("token accepted with another secret")
		}
	}
}

// Admin tokens, other types, a missing or non-string leadId and an expired token prove
// no lead.
func TestLeadIDFromProfileTokenRejectsAdminToken(t *testing.T) {
	const secret = "lead-proof-secret"
	exp := time.Now().Add(time.Hour).Unix()
	cases := map[string]jwt.MapClaims{
		"admin token":       {"type": "admin_auth", "role": "admin", "sub": "a1", "leadId": "lead-1", "exp": exp},
		"other type":        {"type": "refresh", "leadId": "lead-1", "exp": exp},
		"non-string type":   {"type": 7, "leadId": "lead-1", "exp": exp},
		"no leadId":         {"type": "profile", "exp": exp},
		"empty leadId":      {"type": "profile", "leadId": "", "exp": exp},
		"non-string leadId": {"type": "profile", "leadId": 42, "exp": exp},
		"expired":           {"type": "profile", "leadId": "lead-1", "exp": time.Now().Add(-time.Hour).Unix()},
	}
	for name, claims := range cases {
		if got, err := LeadIDFromProfileToken(signTestClaims(t, claims, secret), secret); err == nil {
			t.Errorf("%s: accepted, lead %q", name, got)
		}
	}
}

// A validly signed token with a profile map but a missing or non-string field gives nil,
// not a panic.
func TestGetProfileFromClaimsMissingFieldsNoPanic(t *testing.T) {
	full := func() jwt.MapClaims {
		return jwt.MapClaims{
			"fingerprint": "fp", "leadId": "lead-1",
			"profile": map[string]any{"firstname": "A", "email": "a@example.com", "contactPersona": "major", "shortBio": ""},
		}
	}
	if p := GetProfileFromClaims(full()); p == nil || p.LeadID != "lead-1" {
		t.Fatalf("full claims: %+v", p)
	}
	for _, mutate := range []func(jwt.MapClaims){
		func(c jwt.MapClaims) { delete(c, "fingerprint") },
		func(c jwt.MapClaims) { c["leadId"] = 5 },
		func(c jwt.MapClaims) { delete(c["profile"].(map[string]any), "email") },
		func(c jwt.MapClaims) { c["profile"].(map[string]any)["shortBio"] = nil },
	} {
		claims := full()
		mutate(claims)
		if p := GetProfileFromClaims(claims); p != nil {
			t.Errorf("incomplete claims gave a profile: %+v", p)
		}
	}
}
