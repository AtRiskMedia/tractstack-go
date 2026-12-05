//go:build fts5

package services

import (
	"testing"

	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/security"
)

// On the full schema: leads has no encrypted_code column, a lead stores and reads back
// through the repository, and the browser still gets a fast-pass ciphertext of the
// codeword.
func TestCreateLeadStoresNoEncryptedCode(t *testing.T) {
	site := newOutboxTestSite(t)
	tenantCtx := site.tenantCtx
	aesKey, err := security.GenerateSecureKey(64)
	if err != nil {
		t.Fatal(err)
	}
	tenantCtx.Config.JWTSecret = "lead-schema-jwt-secret"
	tenantCtx.Config.AESKey = aesKey

	rows, err := tenantCtx.Database.Conn.Query(`SELECT name FROM pragma_table_info('leads')`)
	if err != nil {
		t.Fatal(err)
	}
	var columns []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			t.Fatal(err)
		}
		columns = append(columns, name)
	}
	_ = rows.Close()
	if len(columns) == 0 {
		t.Fatal("leads table missing")
	}
	for _, name := range columns {
		if name == "encrypted_code" {
			t.Fatalf("leads still has encrypted_code: %v", columns)
		}
	}

	auth := NewAuthService(workerTestLogger(t), nil, nil)
	result, err := auth.CreateLead("Ada", "ada@example.com", "secret-codeword", "major", "", tenantCtx)
	if err != nil {
		t.Fatal(err)
	}
	if plain, err := security.Decrypt(result.EncryptedCode, aesKey); err != nil || plain != "secret-codeword" {
		t.Errorf("fast-pass ciphertext decrypts to %q, %v", plain, err)
	}
	lead, err := tenantCtx.LeadRepo().FindByEmail("ada@example.com")
	if err != nil || lead == nil || lead.ID != result.Profile.LeadID {
		t.Fatalf("FindByEmail = %+v, %v", lead, err)
	}
}
