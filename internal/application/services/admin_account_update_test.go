package services

import (
	"testing"
)

// An admin's edit of another account sends every field. The account is signed out only
// when its email, role or password really changed.
func TestAdminAccountUpdate_SignsOutOnlyOnRealChange(t *testing.T) {
	ctx, raw := setupAuthTenant(t, "main-pass-1")
	auth := NewAuthService(nil, nil, nil)
	mainLogin := auth.AuthenticateAdminUsername("admin", "main-pass-1", ctx)
	editorLogin := auth.AuthenticateAdminUsername("editor1", "editorpass1", ctx)
	if !mainLogin.Success || !editorLogin.Success {
		t.Fatal("login failed")
	}
	svc := NewAdminAccountService(nil, auth)
	editorID := editorLogin.Principal.Sub
	tokenVersion := func() int {
		var tv int
		if err := raw.QueryRow(`SELECT token_version FROM admins WHERE id = ?`, editorID).Scan(&tv); err != nil {
			t.Fatal(err)
		}
		return tv
	}
	str := func(s string) *string { return &s }

	// The form's payload with only the display name changed.
	if _, err := svc.Update(mainLogin.Principal, editorID, UpdateAdminInput{
		Username: str("editor1"), Email: str(" Editor@Example.com "), DisplayName: str("Ed Renamed"), Role: str("editor"),
	}, ctx); err != nil {
		t.Fatal(err)
	}
	if tv := tokenVersion(); tv != 0 {
		t.Fatalf("token version %d after a display-name edit; want 0", tv)
	}
	if _, ok := auth.ValidateTokenWithRolesPrincipal(editorLogin.Token, ctx, []string{"admin", "editor"}); !ok {
		t.Fatal("the editor was signed out by a display-name edit")
	}

	for name, in := range map[string]UpdateAdminInput{
		"email":    {Email: str("moved@example.com")},
		"role":     {Role: str("admin")},
		"password": {Password: str("a-new-password")},
	} {
		before := tokenVersion()
		if _, err := svc.Update(mainLogin.Principal, editorID, in, ctx); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if tv := tokenVersion(); tv != before+1 {
			t.Errorf("%s change: token version %d; want %d", name, tv, before+1)
		}
	}
}

func TestAdminAccount_EmailMustBeOneAddress(t *testing.T) {
	ctx, _ := setupAuthTenant(t, "main-pass-1")
	auth := NewAuthService(nil, nil, nil)
	mainLogin := auth.AuthenticateAdminUsername("admin", "main-pass-1", ctx)
	editorLogin := auth.AuthenticateAdminUsername("editor1", "editorpass1", ctx)
	svc := NewAdminAccountService(nil, auth)

	for _, email := range []string{"nope", "Ed <ed@example.com>", "a@b.example, c@d.example", ""} {
		email := email
		if _, err := svc.Update(mainLogin.Principal, editorLogin.Principal.Sub, UpdateAdminInput{Email: &email}, ctx); err == nil || err.Error() != "invalid email address" {
			t.Errorf("Update email %q: %v; want invalid email address", email, err)
		}
		if email == "" {
			continue
		}
		if _, err := svc.Create(mainLogin.Principal, CreateAdminInput{Username: "new1", Email: email, Role: "editor", Password: "password-123"}, ctx); err == nil || err.Error() != "invalid email address" {
			t.Errorf("Create email %q: %v; want invalid email address", email, err)
		}
	}
	created, err := svc.Create(mainLogin.Principal, CreateAdminInput{Username: "new1", Email: " New1@Example.com ", Role: "editor", Password: "password-123"}, ctx)
	if err != nil || created.Email != "new1@example.com" {
		t.Fatalf("Create = %+v, %v; want the email trimmed and lower-cased", created, err)
	}
}
