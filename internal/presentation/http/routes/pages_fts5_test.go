//go:build fts5

package routes

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/AtRiskMedia/tractstack-go/internal/application/services"
)

func TestWhatIsKnownOfEachPage(t *testing.T) {
	site := newCampaignsSite(t)
	for _, statement := range []string{
		`UPDATE epinets SET options_payload = '{"promoted":true,"steps":[{"title":"Opened","gateType":"commitmentAction","objectType":"StoryFragment","values":["PAGEVIEWED"]},{"title":"Read","gateType":"commitmentAction","objectType":"Pane","values":["READ","GLOSSED","CLICKED","WATCHED"]}]}'`,
		`INSERT INTO beliefs (id, title, slug, scale, custom_values) VALUES ('b1', 'Why?', 'Why', 'custom', '["Lighting"]')`,
	} {
		if _, err := site.db.Exec(statement); err != nil {
			t.Fatal(err)
		}
	}
	// A section for people who said Lighting, on two pages.
	site.must(http.MethodPost, "/api/v1/nodes/panes/bulk", `{"panes":[{"id":"shared","title":"Lamps","slug":"lamps","isDecorative":false,"optionsPayload":{"nodes":[],"heldBeliefs":{"Why":["Lighting"],"LINKED-BELIEFS":["Other"]}}}]}`, http.StatusOK)
	for _, page := range []struct{ id, slug, title, own string }{{livePageID, "open-page", "Open page", livePaneID}, {draftPageID, draftPageSlug, draftTitle, draftPaneID}} {
		site.must(http.MethodPut, "/api/v1/nodes/storyfragments/"+page.id+"/complete", `{"id":"`+page.id+`","title":"`+page.title+`","slug":"`+page.slug+`","tractStackId":"ts","paneIds":["`+page.own+`","shared"],"created":"2026-12-25T10:00:00Z","changed":"2026-12-25T10:00:00Z"}`, http.StatusOK)
	}
	site.must(http.MethodPost, "/api/v1/admin/campaigns", `{"name":"Talk","code":"talk","pageSlug":"open-page"}`, http.StatusCreated)

	view := func(session, page string) {
		site.act(session, "beliefType=StoryFragment&beliefValue=PAGEVIEWED&beliefId="+page)
	}
	did := func(session, verb, pane string) {
		site.act(session, "beliefType=Pane&duration=50000&beliefValue="+verb+"&beliefId="+pane)
	}
	ann, bo, cy := site.visit(`{"arrival":{"code":"talk"}}`).SessionID, site.visit(`{}`).SessionID, site.visit(`{}`).SessionID
	view(ann, livePageID)
	did(ann, "READ", "shared")
	did(ann, "GLOSSED", livePaneID)
	did(ann, "CLICKED", livePaneID)
	view(bo, livePageID)
	view(cy, "home")
	did(cy, "READ", "shared") // read on another page: not this one's reader

	if recorder := site.send(http.MethodGet, "/api/v1/analytics/pages", "", false); recorder.Code != http.StatusUnauthorized {
		t.Errorf("signed out = %d", recorder.Code)
	}
	site.warm()
	pages := func(query string) map[string]services.PageInsight {
		var answer struct {
			Pages []services.PageInsight `json:"pages"`
		}
		if err := json.Unmarshal(site.must(http.MethodGet, "/api/v1/analytics/pages?startHour=24"+query, "", http.StatusOK).Body.Bytes(), &answer); err != nil {
			t.Fatal(err)
		}
		byID := map[string]services.PageInsight{}
		for _, page := range answer.Pages {
			byID[page.ID] = page
		}
		return byID
	}
	all := pages("")
	if live := all[livePageID]; live.Visitors != 2 || live.Readers != 1 || live.Clickers != 1 || live.CameFrom != "Talk" || len(live.SpeaksTo) != 1 || live.SpeaksTo[0] != "Lighting" {
		t.Errorf("the open page: %+v", live)
	}
	if draft, listed := all[draftPageID]; !listed || draft.Visitors != 0 || draft.Readers != 0 || len(draft.SpeaksTo) != 1 {
		t.Errorf("the draft: %+v", draft)
	}
	if home := all["home"]; home.Visitors != 1 || home.CameFrom != "" || home.SpeaksTo == nil {
		t.Errorf("the home page: %+v", home)
	}
	if live := pages("&campaign=direct")[livePageID]; live.Visitors != 1 || live.Readers != 0 {
		t.Errorf("sliced: %+v", live)
	}
}
