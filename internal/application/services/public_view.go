package services

import (
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/caching/types"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
)

// The rule of drafts: a visitor never learns that a draft exists. Everything a visitor
// may be told of the site's pages and panes is worked out here, from the content map,
// which every write renews. A public route asks this; a signed-in admin or editor sees
// all.

// PublicView says which pages and panes a visitor may see.
type PublicView struct {
	pages     map[string]bool
	panes     map[string]bool
	paneSlugs map[string]bool
}

// Page reports whether a visitor may see a page, by its id.
func (v *PublicView) Page(id string) bool { return v.pages[id] }

// Pane reports whether a visitor may see a pane, by its id: it is on a published page,
// or it is a context page. A pane that is on no page is not public either: it may be
// what is left of a draft that was deleted, or of one that is being saved.
func (v *PublicView) Pane(id string) bool { return v.panes[id] }

// PaneSlug is Pane for a pane's slug.
func (v *PublicView) PaneSlug(slug string) bool { return v.paneSlugs[slug] }

func publicView(items []types.FullContentMapItem) *PublicView {
	view := &PublicView{pages: map[string]bool{}, panes: map[string]bool{}, paneSlugs: map[string]bool{}}
	for _, item := range items {
		if item.Type == "StoryFragment" && item.IsPublished != nil && *item.IsPublished {
			view.pages[item.ID] = true
			for _, pane := range item.Panes {
				view.panes[pane] = true
			}
		}
	}
	for _, item := range items {
		if item.Type != "Pane" {
			continue
		}
		if item.IsContext != nil && *item.IsContext {
			view.panes[item.ID] = true
		}
		if view.panes[item.ID] {
			view.paneSlugs[item.Slug] = true
		}
	}
	return view
}

// publicItems is the content map as a visitor may see it: without drafts, without the
// panes a visitor may not see, and with only the topics of published pages.
func publicItems(items []types.FullContentMapItem) []types.FullContentMapItem {
	view := publicView(items)
	topics := map[string]bool{}
	public := make([]types.FullContentMapItem, 0, len(items))
	for _, item := range items {
		switch item.Type {
		case "StoryFragment":
			if !view.Page(item.ID) {
				continue
			}
			for _, topic := range item.Topics {
				topics[topic] = true
			}
		case "Pane":
			if !view.Pane(item.ID) {
				continue
			}
		}
		public = append(public, item)
	}
	kept := public[:0]
	for _, item := range public {
		if item.Type == "Topic" {
			all := make([]string, 0, len(item.Topics))
			for _, topic := range item.Topics {
				if topics[topic] {
					all = append(all, topic)
				}
			}
			if len(all) == 0 {
				continue
			}
			item.Topics = all
		}
		kept = append(kept, item)
	}
	return kept
}

// PublicView returns what a visitor may see, as of every write made before the call.
func (cms *ContentMapService) PublicView(tenantCtx *tenant.Context) (*PublicView, error) {
	items, err := cms.GetCachedContentMap(tenantCtx)
	if err != nil {
		return nil, err
	}
	return publicView(items), nil
}

// PublicContentMap is the content map as a visitor may see it.
func (cms *ContentMapService) PublicContentMap(tenantCtx *tenant.Context) ([]types.FullContentMapItem, error) {
	items, err := cms.GetCachedContentMap(tenantCtx)
	if err != nil {
		return nil, err
	}
	return publicItems(items), nil
}
