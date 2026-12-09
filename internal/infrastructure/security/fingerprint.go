package security

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"strings"

	"github.com/oklog/ulid/v2"
)

// fingerprintMACBytes is how much of the HMAC-SHA256 a fingerprint token carries.
const fingerprintMACBytes = 16

// fingerprintMAC is the base64url (no padding) of the first 16 bytes of
// HMAC-SHA256(secret, "tractstack-fingerprint|" + tenantID + "|" + fingerprintID).
func fingerprintMAC(tenantID, fingerprintID, secret string) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte("tractstack-fingerprint|" + tenantID + "|" + fingerprintID))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil)[:fingerprintMACBytes])
}

// SignFingerprint returns the token the tractstack_fingerprint cookie stores:
// "<fingerprintID>.<mac>", keyed by the tenant's JWT secret. It returns "" for an empty
// secret (an empty HMAC key would let anyone sign) or an id that is not a ULID.
func SignFingerprint(tenantID, fingerprintID, secret string) string {
	if secret == "" {
		return ""
	}
	if _, err := ulid.ParseStrict(fingerprintID); err != nil {
		return ""
	}
	return fingerprintID + "." + fingerprintMAC(tenantID, fingerprintID, secret)
}

// VerifyFingerprintToken returns the fingerprint id of a token made by SignFingerprint
// for this tenant and secret. A raw id, a changed MAC, another tenant's or secret's
// token, or a part before the dot that is not a ULID all fail.
func VerifyFingerprintToken(tenantID, token, secret string) (string, bool) {
	if secret == "" {
		return "", false
	}
	fingerprintID, mac, found := strings.Cut(token, ".")
	if !found {
		return "", false
	}
	if _, err := ulid.ParseStrict(fingerprintID); err != nil {
		return "", false
	}
	want := fingerprintMAC(tenantID, fingerprintID, secret)
	if !hmac.Equal([]byte(mac), []byte(want)) {
		return "", false
	}
	return fingerprintID, true
}
