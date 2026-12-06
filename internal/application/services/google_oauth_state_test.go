package services

import (
	"testing"
	"time"

	"github.com/AtRiskMedia/tractstack-go/pkg/config"
)

func TestGoogleOAuthState_SingleUse(t *testing.T) {
	svc := NewGoogleOAuthService(nil)
	state, err := svc.GenerateState("default", GoogleOAuthPurposeYouTube)
	if err != nil {
		t.Fatal(err)
	}
	purpose, err := svc.ValidateAndConsumeState("default", state)
	if err != nil || purpose != GoogleOAuthPurposeYouTube {
		t.Fatalf("first use = %q, %v; want the YouTube purpose", purpose, err)
	}
	if _, err := svc.ValidateAndConsumeState("default", state); err == nil || err.Error() != "invalid oauth state" {
		t.Fatalf("second use = %v; want invalid oauth state", err)
	}
	if len(svc.stateMap) != 0 {
		t.Fatalf("%d states kept after use; want 0", len(svc.stateMap))
	}
}

func TestGoogleOAuthState_TenantMismatch(t *testing.T) {
	svc := NewGoogleOAuthService(nil)
	state, _ := svc.GenerateState("one", GoogleOAuthPurposeCalendar)
	if _, err := svc.ValidateAndConsumeState("two", state); err == nil || err.Error() != "oauth state tenant mismatch" {
		t.Fatalf("other tenant = %v; want oauth state tenant mismatch", err)
	}
	// The refused attempt does not use the state up for its own tenant.
	if purpose, err := svc.ValidateAndConsumeState("one", state); err != nil || purpose != GoogleOAuthPurposeCalendar {
		t.Fatalf("own tenant after the refusal = %q, %v", purpose, err)
	}
}

func TestGoogleOAuthState_PrunesExpired(t *testing.T) {
	previous := config.GoogleOAuthStateTTL
	t.Cleanup(func() { config.GoogleOAuthStateTTL = previous })

	svc := NewGoogleOAuthService(nil)
	config.GoogleOAuthStateTTL = -time.Second
	abandoned, _ := svc.GenerateState("default", GoogleOAuthPurposeCalendar)
	_, _ = svc.GenerateState("default", GoogleOAuthPurposeCalendar)
	config.GoogleOAuthStateTTL = time.Minute
	live, _ := svc.GenerateState("default", GoogleOAuthPurposeCalendar)

	if len(svc.stateMap) != 1 {
		t.Fatalf("%d states kept; want only the live one", len(svc.stateMap))
	}
	if _, ok := svc.stateMap[live]; !ok {
		t.Fatal("the live state was pruned")
	}
	if _, err := svc.ValidateAndConsumeState("default", abandoned); err == nil {
		t.Fatal("an expired state was accepted")
	}
}

func TestGoogleOAuthState_ExpiredRefused(t *testing.T) {
	previous := config.GoogleOAuthStateTTL
	t.Cleanup(func() { config.GoogleOAuthStateTTL = previous })
	config.GoogleOAuthStateTTL = -time.Second

	svc := NewGoogleOAuthService(nil)
	state, _ := svc.GenerateState("default", GoogleOAuthPurposeCalendar)
	if _, err := svc.ValidateAndConsumeState("default", state); err == nil || err.Error() != "oauth state expired" {
		t.Fatalf("expired = %v; want oauth state expired", err)
	}
}
