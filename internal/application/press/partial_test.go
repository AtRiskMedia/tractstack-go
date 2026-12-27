package press

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/sitereader"
)

// A section handed over while the plan is written has the brief it will have when the
// plan is whole, so it is not drafted twice.
func TestABriefDoesNotChangeWhileThePlanIsWritten(t *testing.T) {
	whole := `{"look":{"idea":"wheels","palette":{"ink":"#111111","paper":"#FAFAFA","accent":"#aa3300","second":"#224466","quiet":"#dddddd"},"bands":["#fafafa"],"fonts":"Anton + Epilogue","rules":["square corners"]},"menu":[],"footerLine":"x","pages":[{"description":"d","name":"Home","panes":[{"id":"one","kind":"creative","heading":"A","facts":["f1","f9"],"pictures":["p1"],"actions":[{"label":"a","href":"/more"},{"label":"b","href":"https://no.example"}],"background":"FFFFFF","visibleText":[]},{"id":"two","kind":"creative","heading":"C","actions":[]},{"id":"three","kind":"video","videoId":"x","heading":"D"}],"slug":"/"},{"name":"More","panes":[{"id":"four","heading":"E"},{"id":"five","heading":"F"}],"slug":"more"}]}`
	service := &Service{now: func() time.Time { return time.Unix(0, 0) }}
	read := &readResult{Site: &sitereader.Site{}, Pictures: []StoredPicture{{ID: "p1", Width: 9, Height: 9}}}
	study := Study{Name: "N", Language: "en", Facts: []Fact{{ID: "f1", Fact: "F", Quote: "f"}}}
	b := &build{steps: map[string]*step{}}
	rules := b.rules(study, Deck{}, &Lists{}, read)
	var full Plan
	if err := json.Unmarshal([]byte(whole), &full); err != nil {
		t.Fatal(err)
	}
	rules.tidy(&full)
	stored, _ := json.Marshal(full)
	b.steps["plan"] = &step{State: done, Result: stored}
	want := map[string]string{}
	_, _, rows := service.pages(b, study, read)
	for _, row := range rows {
		for _, part := range row {
			want[part.pane.ID] = part.brief.Key
		}
	}
	delete(b.steps, "plan")
	// The order a model is sent the names in is the order it writes them in.
	for _, pair := range [][2]string{{`"look"`, `"pages"`}, {`"name"`, `"panes"`}} {
		if sent := string(planSchema([]string{"creative"}, nil)); strings.Index(sent, pair[0]) > strings.Index(sent, pair[1]) {
			t.Errorf("%s is asked for after %s", pair[0], pair[1])
		}
	}
	seen := 0
	for i := range whole {
		plan, ok := half(whole[:i])
		if !ok {
			continue
		}
		rules.tidy(&plan)
		b.partial = &plan
		_, _, rows := service.pages(b, study, read)
		for _, row := range rows {
			for _, part := range row {
				if part.brief == nil {
					continue
				}
				seen++
				if want[part.pane.ID] != part.brief.Key {
					t.Fatalf("at %d the brief of %s is another:\n%s\n%s", i, part.pane.ID, part.brief.Topic, part.brief.Notes)
				}
			}
		}
	}
	if seen == 0 {
		t.Error("no section was ready before the whole plan")
	}
}
