//go:build fts5

package routes

import (
	"net/http"
	"strings"
	"testing"
)

func TestEditTheEpinet(t *testing.T) {
	site := newCampaignsSite(t)
	if _, err := site.db.Exec(`INSERT INTO beliefs (id, title, slug, scale, custom_values) VALUES ('b1', 'Who?', 'Persona', 'custom', '["Developer","Marketer"]'), ('b2', 'Demo?', 'Demo', 'yn', NULL)`); err != nil {
		t.Fatal(err)
	}
	const (
		who     = `{"title":"Who they are","gateType":"identifyAs","beliefSlug":"Persona","values":["Developer","Marketer"]}`
		entered = `{"title":"Entered","gateType":"commitmentAction","objectType":"StoryFragment","values":["ENTERED"]}`
		opened  = `{"title":"Opened","gateType":"commitmentAction","objectType":"StoryFragment","values":["PAGEVIEWED"]}`
		read    = `{"title":"Read","gateType":"commitmentAction","objectType":"Pane","values":["READ","GLOSSED"]}`
		goal    = `{"title":"Goal","gateType":"conversionAction","objectType":"StoryFragment","values":["PAGEVIEWED"],"objectIds":["home"]}`
	)
	save := func(steps ...string) (int, string) {
		recorder := site.send(http.MethodPut, "/api/v1/nodes/epinets/e1", `{"title":"My Tract Stack","steps":[`+strings.Join(steps, ",")+`]}`, true)
		return recorder.Code, recorder.Body.String()
	}
	stored := func() string {
		var payload string
		if err := site.db.QueryRow(`SELECT options_payload FROM epinets WHERE id = 'e1'`).Scan(&payload); err != nil {
			t.Fatal(err)
		}
		return payload
	}

	for why, steps := range map[string][]string{
		"no steps":                    {},
		"no page views":               {entered, read},
		"page views of one page only": {strings.Replace(opened, `"values"`, `"objectIds":["home"],"values"`, 1)},
		"the same thing twice":        {opened, strings.Replace(opened, "Opened", "Again", 1)},
		"part of the same thing":      {opened, strings.Replace(strings.Replace(opened, "Opened", "Home", 1), `"values"`, `"objectIds":["home"],"values"`, 1)},
		"one question twice":          {who, opened, who},
		"two goals":                   {opened, goal, strings.Replace(goal, `"home"`, `"`+livePageID+`"`, 1)},
		"no such question":            {strings.Replace(who, "Persona", "Nobody", 1), opened},
		"a question of another kind":  {strings.Replace(who, "Persona", "Demo", 1), opened},
		"no such page":                {opened, strings.Replace(goal, `"home"`, `"gone"`, 1)},
		"a pane that is a page":       {opened, `{"title":"X","gateType":"commitmentAction","objectType":"Pane","values":["PAGEVIEWED"]}`},
		"another gate":                {opened, `{"title":"X","gateType":"other","values":["READ"]}`},
		"no name":                     {strings.Replace(opened, "Opened", " ", 1)},
		"nothing that counts":         {opened, `{"title":"X","gateType":"commitmentAction","objectType":"Pane","values":[]}`},
		"nine steps":                  {opened, read, who, entered, goal, goal, goal, goal, goal},
	} {
		if code, body := save(steps...); code != http.StatusBadRequest {
			t.Errorf("%s = %d %s", why, code, body)
		}
	}
	if recorder := site.send(http.MethodPut, "/api/v1/nodes/epinets/e1", `{}`, false); recorder.Code != http.StatusUnauthorized {
		t.Errorf("signed out = %d", recorder.Code)
	}

	if code, body := save(who, entered, opened, read, goal); code != http.StatusOK {
		t.Fatalf("a good journey = %d %s", code, body)
	}
	if payload := stored(); !strings.Contains(payload, `"promoted":true`) || strings.Count(payload, "gateType") != 5 {
		t.Errorf("stored %s", payload)
	}

	// A step added today counts what happened before it.
	visitor := site.visit(`{}`)
	site.enter(visitor.SessionID)
	site.act(visitor.SessionID, "beliefId=Persona&beliefType=Belief&beliefObject=Developer")
	if code, _ := save(opened); code != http.StatusOK {
		t.Fatal("removing steps failed")
	}
	if code, _ := save(who, opened, goal); code != http.StatusOK {
		t.Fatal("adding steps failed")
	}
	if j, _ := site.journey("", true); j.visitors("Who? - Developer") != 1 || j.visitors("PAGEVIEWED - Home") != 1 {
		t.Errorf("after adding a step: %+v", j.Epinet.Nodes)
	}

	// The step follows the question: a new answer is added, an old one stays.
	site.must(http.MethodPut, "/api/v1/nodes/beliefs/b1", `{"id":"b1","title":"Who?","slug":"Persona","scale":"custom","customValues":["Marketer","Agency"]}`, http.StatusOK)
	if payload := stored(); !strings.Contains(payload, `["Developer","Marketer","Agency"]`) || !strings.Contains(payload, `"promoted":true`) {
		t.Errorf("after a new answer: %s", payload)
	}

	// A question deleted since does not stand in the way of another change.
	if _, err := site.db.Exec(`DELETE FROM heldbeliefs`); err != nil {
		t.Fatal(err)
	}
	site.must(http.MethodDelete, "/api/v1/nodes/beliefs/b1", "", http.StatusOK)
	if code, body := save(who, entered, opened); code != http.StatusOK {
		t.Errorf("with a deleted question = %d %s", code, body)
	}
}
