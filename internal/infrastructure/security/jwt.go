// Package security provides JWT token utilities
package security

import (
	"errors"
	"log"
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/domain/user"
	"github.com/golang-jwt/jwt/v5"
)

// ErrEmptyJWTSecret is returned when a token would be signed or checked with an empty
// key: HMAC accepts an empty key, so anyone could sign a token that passes.
var ErrEmptyJWTSecret = errors.New("jwt secret is empty")

// ValidateJWT validates a JWT token and returns the claims
func ValidateJWT(tokenString, jwtSecret string) (jwt.MapClaims, error) {
	if jwtSecret == "" {
		return nil, ErrEmptyJWTSecret
	}
	token, err := jwt.Parse(tokenString, func(_ *jwt.Token) (any, error) {
		return []byte(jwtSecret), nil
	}, jwt.WithValidMethods([]string{"HS256"}))
	if err != nil {
		return nil, err
	}
	if claims, ok := token.Claims.(jwt.MapClaims); ok && token.Valid {
		return claims, nil
	}
	return nil, errors.New("invalid token")
}

// GetProfileFromClaims extracts a profile from JWT claims. It returns nil when the
// claims have no profile map or any field is missing or not a string.
func GetProfileFromClaims(claims jwt.MapClaims) *user.Profile {
	profileData, ok := claims["profile"].(map[string]any)
	if !ok {
		return nil
	}
	fingerprint, ok1 := claims["fingerprint"].(string)
	leadID, ok2 := claims["leadId"].(string)
	firstname, ok3 := profileData["firstname"].(string)
	email, ok4 := profileData["email"].(string)
	contactPersona, ok5 := profileData["contactPersona"].(string)
	shortBio, ok6 := profileData["shortBio"].(string)
	if !ok1 || !ok2 || !ok3 || !ok4 || !ok5 || !ok6 {
		return nil
	}
	return &user.Profile{
		Fingerprint:    fingerprint,
		LeadID:         leadID,
		Firstname:      firstname,
		Email:          email,
		ContactPersona: contactPersona,
		ShortBio:       shortBio,
	}
}

// ErrNotProfileToken is returned by LeadIDFromProfileToken for a valid token that is
// not a lead's profile token.
var ErrNotProfileToken = errors.New("not a profile token")

// LeadIDFromProfileToken returns the lead id a profile token proves. Both shapes are
// accepted: GenerateProfileToken's (no type) and the codeword sign-in's (type
// "profile"). Admin tokens (type "admin_auth") and any other type are refused, as is a
// token without a non-empty string leadId.
func LeadIDFromProfileToken(token, secret string) (string, error) {
	claims, err := ValidateJWT(token, secret)
	if err != nil {
		return "", err
	}
	if tokenType, present := claims["type"]; present {
		if s, ok := tokenType.(string); !ok || s != "profile" {
			return "", ErrNotProfileToken
		}
	}
	leadID, ok := claims["leadId"].(string)
	if !ok || leadID == "" {
		return "", ErrNotProfileToken
	}
	return leadID, nil
}

// GenerateProfileToken creates a JWT token for a user profile
func GenerateProfileToken(profile *user.Profile, jwtSecret, aesKey string) (string, error) {
	if jwtSecret == "" {
		return "", ErrEmptyJWTSecret
	}
	sharedULID := GenerateULID()
	encryptedULID, err := Encrypt(sharedULID, aesKey)
	if err != nil {
		log.Printf("ERROR: Failed to encrypt ULID in GenerateProfileToken: %v", err)
		return "", err
	}

	claims := jwt.MapClaims{
		"fingerprint": profile.Fingerprint,
		"leadId":      profile.LeadID,
		"profile": map[string]string{
			"firstname":      profile.Firstname,
			"email":          profile.Email,
			"contactPersona": profile.ContactPersona,
			"shortBio":       profile.ShortBio,
		},
		"encryptedEmail": encryptedULID,
		"encryptedCode":  encryptedULID,
		"iat":            time.Now().UTC().Unix(),
		"exp":            time.Now().UTC().Add(30 * 24 * time.Hour).Unix(),
	}

	token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	result, err := token.SignedString([]byte(jwtSecret))
	if err != nil {
		log.Printf("ERROR: Failed to sign JWT token: %v", err)
		return "", err
	}

	return result, nil
}
