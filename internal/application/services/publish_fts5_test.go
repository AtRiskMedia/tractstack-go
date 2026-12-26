//go:build fts5

package services

import (
	"errors"
	"testing"
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/domain/entities/content"
)

// Drafts on Turso, through its stand-in: a page is made a draft, published and made a
// draft again, and the server's own copies follow each time.
func TestPublishOnTurso(t *testing.T) {
	x := newSavesTest(t)
	seen := func() (page, listed bool) {
		t.Helper()
		node, err := x.pages.GetByID(x.ctx, "new")
		if err != nil || node == nil {
			t.Fatalf("the page: %v %v", node, err)
		}
		view, err := x.maps.PublicView(x.ctx)
		if err != nil {
			t.Fatal(err)
		}
		return node.IsPublished, view.Page("new")
	}
	if err := x.pages.Create(x.ctx, &content.StoryFragmentNode{
		ID: "new", Title: "New page", Slug: "new-page", TractStackID: "ts", Created: time.Now(), IsPublished: true,
	}); err != nil {
		t.Fatal(err)
	}
	for _, want := range []bool{false, true, false} {
		if want {
			if _, err := x.pages.SetPublished(x.ctx, "new", true); err != nil {
				t.Fatal(err)
			}
		} else if page, _ := seen(); page {
			if _, err := x.pages.SetPublished(x.ctx, "new", false); err != nil {
				t.Fatal(err)
			}
		}
		if page, listed := seen(); page != want || listed != want {
			t.Errorf("published %v, listed %v; want both %v", page, listed, want)
		}
	}
	x.want("stored", x.stored(`SELECT is_published FROM storyfragments WHERE id = 'new'`), "false")
	if _, err := x.pages.SetPublished(x.ctx, "sf", false); !errors.Is(err, ErrHomePageIsPublic) {
		t.Errorf("the home page made a draft: %v", err)
	}
}
