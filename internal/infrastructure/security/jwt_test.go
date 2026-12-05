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
