//go:build fts5

package routes

import (
	"fmt"
	"sync"
	"testing"
)

func (s *draftsSite) rows() string {
	s.Helper()
	return fmt.Sprintf("%d visitors, %d visits, %d campaigns", s.count(`SELECT COUNT(*) FROM fingerprints`), s.count(`SELECT COUNT(*) FROM visits`), s.count(`SELECT COUNT(*) FROM campaigns`))
}

// A request is not a visitor. Nothing is written until a browser does something.
func TestCrawlersLeaveNothing(t *testing.T) {
	site := newCampaignsSite(t)
	for i := range 1000 {
		visit := site.visit(fmt.Sprintf(`{"arrival":{"referrerHost":"spam-%d.example"}}`, i))
		if i%10 == 0 { // one that keeps its cookies and asks again
			site.visit(fmt.Sprintf(`{"sessionId":%q,"fingerprintToken":%q}`, visit.SessionID, visit.FingerprintToken))
		}
	}
	if got := site.rows(); got != "0 visitors, 0 visits, 0 campaigns" {
		t.Fatalf("a crawl left %s", got)
	}

	person := site.visit(`{"arrival":{"referrerHost":"blog.example"}}`)
	site.enter(person.SessionID)
	if got := site.rows(); got != "1 visitors, 1 visits, 1 campaigns" {
		t.Errorf("one person left %s", got)
	}
	if n := site.count(`SELECT COUNT(*) FROM visits v JOIN campaigns c ON c.id = v.campaign_id JOIN actions a ON a.visit_id = v.id
		WHERE v.id = ? AND v.fingerprint_id = ? AND c.name = 'blog.example' AND a.fingerprint_id = v.fingerprint_id`, person.VisitID, person.Fingerprint); n != 2 {
		t.Errorf("%d events tied to the visit and where it came from", n)
	}

	// Two first events at once.
	both := site.visit(`{}`)
	var events sync.WaitGroup
	for _, verb := range []string{"ENTERED", "PAGEVIEWED"} {
		events.Go(func() {
			site.act(both.SessionID, "beliefId=home&beliefType=StoryFragment&beliefValue="+verb)
		})
	}
	events.Wait()
	if n := site.count(`SELECT COUNT(*) FROM actions WHERE fingerprint_id = ?`, both.Fingerprint); n != 2 || site.rows() != "2 visitors, 2 visits, 1 campaigns" {
		t.Errorf("two events at once: %d stored, %s", n, site.rows())
	}
}

// A visitor with no row yet is the same visitor after a restart, by their signed id.
func TestUnwrittenVisitorSurvivesARestart(t *testing.T) {
	site := newCampaignsSite(t)
	first := site.visit(`{}`)
	site.restart()
	again := site.visit(fmt.Sprintf(`{"sessionId":%q,"fingerprintToken":%q}`, first.SessionID, first.FingerprintToken))
	if again.Fingerprint != first.Fingerprint || site.rows() != "0 visitors, 0 visits, 0 campaigns" {
		t.Fatalf("before %+v, after %+v; %s", first, again, site.rows())
	}
	site.enter(again.SessionID)
	site.restart()
	later := site.visit(fmt.Sprintf(`{"sessionId":%q,"fingerprintToken":%q}`, first.SessionID, first.FingerprintToken))
	if later.Fingerprint != first.Fingerprint || later.VisitID != again.VisitID || site.rows() != "1 visitors, 1 visits, 0 campaigns" {
		t.Errorf("once written, after a restart: %+v; %s", later, site.rows())
	}
	forged := site.visit(fmt.Sprintf(`{"sessionId":"01MARM22Y3BWYMRCVMKEXPBGQX","fingerprintToken":%q}`, first.Fingerprint+".forged"))
	if forged.Fingerprint == first.Fingerprint {
		t.Error("a forged id was taken")
	}
}
