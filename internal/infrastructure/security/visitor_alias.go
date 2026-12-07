package security

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
)

// VisitorAlias is the code analytics answers show in place of a visitor's
// fingerprint id: the first 16 hex characters of an HMAC-SHA256 of the id under the
// tenant's secret. It is stable for a visitor on a tenant, differs between tenants,
// and cannot be turned back into the fingerprint id. The analytics routes can be
// public (EXPOSE_ANALYTICS), so no answer of theirs carries a fingerprint id.
func VisitorAlias(tenantID, fingerprintID, secret string) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte("tractstack-visitor-alias|" + tenantID + "|" + fingerprintID))
	return hex.EncodeToString(mac.Sum(nil))[:16]
}
