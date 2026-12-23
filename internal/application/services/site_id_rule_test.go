package services

import (
	"errors"
	"strings"
	"testing"
)

// siteIDRuleCases are ids with whether the site id rule accepts them: 3 to 12
// characters, lowercase letters and digits, "-" only between the first and the last. A
// site id becomes the first part of a hostname, which may not start or end with "-".
// pkg/config tests the same ids against the installer and the uninstaller.
var siteIDRuleCases = []struct {
	id string
	ok bool
}{
	{"abc", true}, {"a-c", true}, {"a1b2c3", true}, {"sneaky-psg1", true}, {"123", true},
	{"a--b", true}, {"abcdefghijkl", true}, {"default", true},
	{"-ab", false}, {"ab-", false}, {"-a-", false}, {"---", false}, {"ab", false}, {"a", false},
	{"", false}, {"abcdefghijklm", false}, {"Abc", false}, {"ab_c", false}, {"ab.c", false},
	{"ab c", false}, {"../etc", false}, {"abc\n", false},
}

// Go's two copies of the rule, the tenant id of a provisioning request and the site id
// of an install path, are the same rule.
func TestSiteIDRule(t *testing.T) {
	if tenantIDPattern.String() != siteID.String() {
		t.Errorf("tenantIDPattern is %s and siteID is %s", tenantIDPattern, siteID)
	}
	for _, c := range siteIDRuleCases {
		if got := tenantIDPattern.MatchString(c.id); got != c.ok {
			t.Errorf("tenantIDPattern accepts %q = %v, want %v", c.id, got, c.ok)
		}
		if got := siteID.MatchString(c.id); got != c.ok {
			t.Errorf("siteID accepts %q = %v, want %v", c.id, got, c.ok)
		}
	}
}

// A rebuild trigger is written only for an install whose folder name is a site id.
func TestPublishTarget_SiteIDRule(t *testing.T) {
	for _, c := range siteIDRuleCases {
		if c.id == "" || strings.ContainsAny(c.id, "/\n") {
			continue // not a single folder name
		}
		got, ok := PublishTargetFromBackend("/home/t8k/sites/" + c.id + "/t8k-go-server/")
		if ok != c.ok {
			t.Errorf("site folder %q: publish target = %v, want %v", c.id, ok, c.ok)
		}
		if ok && got.Site != c.id {
			t.Errorf("site folder %q: target site %q", c.id, got.Site)
		}
	}
}

// A provisioning request for an id outside the rule is refused before anything is
// read or written, with a message that states the rule.
func TestProvisionRefusesTenantIDOutsideRule(t *testing.T) {
	s := &MultiTenantService{}
	for _, c := range siteIDRuleCases {
		if c.ok {
			continue
		}
		err := s.validateProvisionRequest(ProvisionRequest{TenantID: c.id, AdminEmail: "owner@example.com", AdminPassword: "password-123"})
		var refusal *SetupRefusal
		if !errors.As(err, &refusal) || refusal.Kind != SetupInvalid {
			t.Errorf("tenant id %q: err = %v, want an invalid-request refusal", c.id, err)
			continue
		}
		if want := "The tenant ID must be 3-12 characters: lowercase letters and digits, with hyphens only between the first and last"; refusal.Message != want {
			t.Errorf("tenant id %q: message %q, want %q", c.id, refusal.Message, want)
		}
	}
}
