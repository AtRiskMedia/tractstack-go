package handlers

import "testing"

func TestSandboxSecretAllowed(t *testing.T) {
	const secret = "sandbox-test-secret"
	cases := []struct {
		name        string
		header      string
		secret      string
		multiTenant bool
		want        bool
	}{
		{"single-tenant, the secret", "Bearer " + secret, secret, false, true},
		{"multi-tenant, the secret", "Bearer " + secret, secret, true, false},
		{"wrong secret", "Bearer wrong-secret", secret, false, false},
		{"one character off", "Bearer sandbox-test-secreT", secret, false, false},
		{"a prefix of the secret", "Bearer sandbox-test", secret, false, false},
		{"the secret plus more", "Bearer " + secret + "x", secret, false, false},
		{"no secret configured, empty token", "Bearer ", "", false, false},
		{"no secret configured, some token", "Bearer anything", "", false, false},
		{"no header", "", secret, false, false},
		{"the secret without Bearer", secret, secret, false, false},
		{"another scheme", "Basic " + secret, secret, false, false},
		{"lower-case scheme", "bearer " + secret, secret, false, false},
	}
	for _, tc := range cases {
		if got := sandboxSecretAllowed(tc.header, tc.secret, tc.multiTenant); got != tc.want {
			t.Errorf("%s: got %v, want %v", tc.name, got, tc.want)
		}
	}
}
