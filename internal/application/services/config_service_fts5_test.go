//go:build fts5

package services

import (
	"context"
	"testing"

	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/database"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
	"golang.org/x/crypto/bcrypt"
)

// siteWithSchema is a worker test site whose tenant database has the full schema.
func siteWithSchema(t *testing.T, changes map[string]any) (*workerTestSite, *tenant.Context) {
	t.Helper()
	site := newWorkerTestSite(t, changes)
	tenantCtx := siteContext(t, site)
	if err := database.NewTableCreator().CreateSchema(t.Context(), tenantCtx.Database.Conn); err != nil {
		t.Fatal(err)
	}
	return site, tenantCtx
}

// The main admin's new token is minted from the stored hash, not the request context's
// old one, so it is valid on the next request (which gets the published context).
func TestChangeOwnPasswordUsesNewHash(t *testing.T) {
	logger := workerTestLogger(t)
	oldHash, err := bcrypt.GenerateFromPassword([]byte("old-password-1"), bcrypt.DefaultCost)
	if err != nil {
		t.Fatal(err)
	}
	site, tenantCtx := siteWithSchema(t, map[string]any{
		"ADMIN_PASSWORD_HASH": string(oldHash),
		"JWT_SECRET":          "test-jwt-secret-at-least-32-bytes!!",
	})
	if err := database.EnsureMainAdmin(t.Context(), tenantCtx.Database.Conn, "a@example.com"); err != nil {
		t.Fatal(err)
	}
	var mainID string
	if err := tenantCtx.Database.Conn.QueryRow(`SELECT id FROM admins WHERE is_main = 1`).Scan(&mainID); err != nil {
		t.Fatal(err)
	}

	auth := NewAuthService(logger, nil, NewConfigService(logger))
	principal := &AdminPrincipal{Sub: mainID, IsMain: true, Role: "admin"}
	token, err := auth.ChangeOwnPassword(principal, "old-password-1", "new-password-123", tenantCtx)
	if err != nil {
		t.Fatal(err)
	}

	published := siteContext(t, site)
	if bcrypt.CompareHashAndPassword([]byte(published.Config.AdminPasswordHash), []byte("new-password-123")) != nil {
		t.Fatal("the new hash was not published")
	}
	if _, valid := auth.ValidateTokenWithRolesPrincipal(token, published, []string{"admin"}); !valid {
		t.Fatal("the token minted after the change is not valid against the stored hash")
	}
}

// A push notification handled through a context from before Disconnect YouTube records
// its time without putting the channel keys or tokens back.
func TestDisconnectYouTubeNotUndoneByStaleWrite(t *testing.T) {
	logger := workerTestLogger(t)
	site, stale := siteWithSchema(t, nil)
	configService := NewConfigService(logger)
	contentMap := NewContentMapService(logger)
	resources := NewResourceService(logger, contentMap, NewImageFileService(logger, contentMap))
	youtube := NewYouTubeService(logger, NewGoogleOAuthService(logger), configService, resources)

	// The calendar slot is in use (workerTestEnv), so Disconnect makes no revoke call.
	swapDefaultTransport(t, failOnRequest(t))
	if _, err := youtube.Disconnect(context.Background(), siteContext(t, site)); err != nil {
		t.Fatal(err)
	}

	feed := []byte(`<feed xmlns="http://www.w3.org/2005/Atom"></feed>`)
	if err := youtube.HandleNotification(context.Background(), stale, feed); err != nil {
		t.Fatal(err)
	}

	stored := loadSiteConfig(t)
	if stored.YouTubeChannelID != "" || stored.YouTubeRefreshToken != "" || stored.YouTubePrivacyAccepted {
		t.Fatalf("a stale write undid Disconnect: channel %q, refresh token set %v, privacy %v",
			stored.YouTubeChannelID, stored.YouTubeRefreshToken != "", stored.YouTubePrivacyAccepted)
	}
	if stored.YouTubeWebSubLastNotice == "" {
		t.Fatal("the notification time was not stored")
	}
	if published := siteContext(t, site).Config; published.YouTubeChannelID != "" {
		t.Fatal("the published config has the channel back")
	}
}

// Disconnect YouTube unsubscribes the callback that was subscribed, and the hub's
// verification is confirmed although the channel and the secret are already cleared.
func TestDisconnectYouTubeUnsubscribesTheSubscribedCallback(t *testing.T) {
	site := newHubTestSite(t, nil)
	tenantCtx := siteContext(t, site.workerTestSite)
	if err := database.NewTableCreator().CreateSchema(t.Context(), tenantCtx.Database.Conn); err != nil {
		t.Fatal(err)
	}
	logger := workerTestLogger(t)
	contentMap := NewContentMapService(logger)
	site.youtube.resourceService = NewResourceService(logger, contentMap, NewImageFileService(logger, contentMap))

	if err := site.subscribe(hubTestBase); err != nil {
		t.Fatal(err)
	}
	// The calendar slot is in use (workerTestEnv), so Disconnect makes no revoke call.
	if _, err := site.youtube.Disconnect(context.Background(), siteContext(t, site.workerTestSite)); err != nil {
		t.Fatal(err)
	}
	if len(site.posts) != 2 || site.posts[1].Get("hub.mode") != "unsubscribe" || site.posts[1].Get("hub.callback") != site.posts[0].Get("hub.callback") {
		t.Fatal("Disconnect did not unsubscribe the subscribed callback")
	}
	if stored := loadSiteConfig(t); stored.YouTubeHubSecret != "" || stored.YouTubeWebhookBase != "" {
		t.Fatal("Disconnect left the push subscription keys")
	}
	if !site.hubAsks(siteContext(t, site.workerTestSite), site.posts[1], "") {
		t.Fatal("the hub's unsubscribe was refused")
	}
	if site.hubAsks(siteContext(t, site.workerTestSite), site.posts[0], hubTestLease) {
		t.Fatal("a late subscribe was accepted after Disconnect")
	}
}
