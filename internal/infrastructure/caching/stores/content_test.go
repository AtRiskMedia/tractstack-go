package stores_test

import (
	"testing"

	"github.com/AtRiskMedia/tractstack-go/internal/domain/entities/content"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/caching/manager"
)

const contentTestTenant = "test-tenant"

func TestSetBeliefSlugKey(t *testing.T) {
	cm := manager.NewManager(nil)
	cm.InitializeTenant(contentTestTenant)

	cm.SetBelief(contentTestTenant, &content.BeliefNode{ID: "b1", Slug: "likes", Title: "Likes", Scale: "yn"}, cm.ContentVersion(contentTestTenant))

	id, found := cm.GetContentBySlug(contentTestTenant, "belief:likes")
	if !found || id != "b1" {
		t.Fatalf(`GetContentBySlug("belief:likes") = %q, %v; want "b1", true`, id, found)
	}
	if _, found := cm.GetContentBySlug(contentTestTenant, "likes"); found {
		t.Error("unprefixed belief slug still written")
	}

	// InvalidateBelief removes the key it now finds.
	cm.InvalidateBelief(contentTestTenant, "b1")
	if _, found := cm.GetContentBySlug(contentTestTenant, "belief:likes"); found {
		t.Error("belief slug still resolves after InvalidateBelief")
	}
}

func TestSetBeliefRenameDropsOldSlug(t *testing.T) {
	cm := manager.NewManager(nil)
	cm.InitializeTenant(contentTestTenant)

	cm.SetBelief(contentTestTenant, &content.BeliefNode{ID: "b1", Slug: "likes", Title: "Likes", Scale: "yn"}, cm.ContentVersion(contentTestTenant))
	cm.SetBelief(contentTestTenant, &content.BeliefNode{ID: "b1", Slug: "loves", Title: "Loves", Scale: "yn"}, cm.ContentVersion(contentTestTenant))

	if _, found := cm.GetContentBySlug(contentTestTenant, "belief:likes"); found {
		t.Error("old slug still resolves after rename")
	}
	if id, found := cm.GetContentBySlug(contentTestTenant, "belief:loves"); !found || id != "b1" {
		t.Errorf(`GetContentBySlug("belief:loves") = %q, %v; want "b1", true`, id, found)
	}
}
