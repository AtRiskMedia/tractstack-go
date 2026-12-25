package services

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"errors"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"golang.org/x/net/dns/dnsmessage"

	"github.com/AtRiskMedia/tractstack-go/internal/testsupport"
	"github.com/AtRiskMedia/tractstack-go/pkg/config"
)

// domainsTestSite is a production install under a temp T8KHome with a site.env, and DNS
// and the redirect question replaced by tables.
type domainsTestSite struct {
	*rebuildTestSite
	domains   *DomainsService
	addresses map[string][]string
	redirects map[string][2]string // name -> status as text, location; absent: no connection
}

func newDomainsTestSite(t *testing.T, siteEnv string) *domainsTestSite {
	t.Helper()
	s := &domainsTestSite{
		rebuildTestSite: newRebuildTestSite(t, "mysite"),
		addresses:       map[string][]string{"example.com": {"203.0.113.10", "2001:db8::10"}},
		redirects:       map[string][2]string{},
	}
	s.domains = NewDomainsService(testsupport.QuietLogger(t))
	if siteEnv != "" {
		mustWrite(t, filepath.Join(s.base, "site.env"), siteEnv)
	}
	prevEnv, prevLookup, prevFetch, prevResolvers := ServerEnvFile, lookupAddresses, fetchRedirect, dnsResolvers
	ServerEnvFile = filepath.Join(s.home, "server.env")
	lookupAddresses = func(_ context.Context, name string) []string {
		return sortedUnique(s.addresses[name])
	}
	fetchRedirect = func(_ context.Context, name string) (int, string, error) {
		answer, ok := s.redirects[name]
		if !ok {
			return 0, "", errors.New("no connection")
		}
		status := 301
		if answer[0] != "301" {
			status = 200
		}
		return status, answer[1], nil
	}
	dnsResolvers = func() []string { return nil }
	t.Cleanup(func() {
		ServerEnvFile, lookupAddresses, fetchRedirect, dnsResolvers = prevEnv, prevLookup, prevFetch, prevResolvers
	})
	return s
}

func (s *domainsTestSite) jobFile(id, suffix string) string {
	return filepath.Join(s.base, "domain-jobs", id+suffix)
}

// writeTestCertificate writes a certificate with the given names where the site serves it.
func writeTestCertificate(t *testing.T, path string, notAfter time.Time, names ...string) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: names[0]},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     notAfter,
		DNSNames:     names,
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	mustWrite(t, path, string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})))
}

const siteEnvWithRedirects = "# Written by the TractStack installer.\nPORT=20001\nT8K_DOMAIN=example.com\nT8K_REDIRECT_DOMAINS=a.com,b.ca\nT8K_CERT_NAME=example.com\n"

func TestValidHostnameAndRedirectNamesFault(t *testing.T) {
	for name, want := range map[string]bool{
		"example.com": true, "a.b-c.example.com": true, "localhost": true, "xn--bcher-kva.example": true,
		"": false, "Example.com": false, "a_b.com": false, "-a.com": false, "a-.com": false, "a..com": false,
		".a.com": false, "a.com.": false, "a.com; id": false, "*.a.com": false, "a com": false,
		strings.Repeat("a", 64) + ".com": false, strings.Repeat("a.", 126) + "a": true, strings.Repeat("a.", 126) + "aa": false,
	} {
		if got := ValidHostname(name); got != want {
			t.Errorf("ValidHostname(%q) = %v, want %v", name, got, want)
		}
	}

	cases := []struct {
		multi bool
		names []string
		want  string
	}{
		{false, nil, ""},
		{false, []string{"a.com", "b.ca"}, ""},
		// A redirect domain may be the parent or the child of the domain.
		{false, []string{"app.example.com"}, ""},
		{false, []string{"Bad.com"}, "'Bad.com' is not a hostname"},
		{false, []string{"a.com", "a.com"}, "'a.com' is named twice."},
		{false, []string{"example.com"}, "'example.com' is the site's own domain"},
		{false, []string{"www.example.com"}, "'www.example.com' already redirects to example.com"},
		{true, []string{"tenant1.example.com"}, "'tenant1.example.com' is under example.com, where this multi-tenant site's tenants live."},
		{true, []string{"a.com"}, ""},
		{false, []string{"notexample.com"}, ""},
	}
	for _, c := range cases {
		got := RedirectNamesFault("example.com", c.multi, c.names)
		if (c.want == "") != (got == "") || !strings.Contains(got, c.want) {
			t.Errorf("RedirectNamesFault(multi=%v, %v) = %q, want %q", c.multi, c.names, got, c.want)
		}
	}
}

func TestDomainsState(t *testing.T) {
	s := newDomainsTestSite(t, siteEnvWithRedirects)
	mustWrite(t, ServerEnvFile, "# Written by TractStack.\nT8K_CHALLENGE_DOMAIN=tractstack.com\n")
	lastDay := time.Now().Add(60 * 24 * time.Hour)
	writeTestCertificate(t, filepath.Join(s.base, "certs", "fullchain.pem"), lastDay, "example.com", "a.com", "*.example.com")
	// a.com points here and redirects; b.ca is behind a proxy and still redirects.
	s.addresses["a.com"] = []string{"203.0.113.10"}
	s.addresses["b.ca"] = []string{"104.16.0.1"}
	s.redirects["a.com"] = [2]string{"301", "https://example.com/t8k-check"}
	s.redirects["b.ca"] = [2]string{"301", "https://example.com/t8k-check"}

	state, err := s.domains.State()
	if err != nil {
		t.Fatal(err)
	}
	if state.Domain != "example.com" || state.MultiTenant || state.ChallengeDomain != "tractstack.com" || state.Job != "" {
		t.Errorf("state = %+v", state)
	}
	if strings.Join(state.Addresses, " ") != "2001:db8::10 203.0.113.10" {
		t.Errorf("addresses = %v", state.Addresses)
	}
	want := []DomainsRedirect{
		{Name: "a.com", PointsHere: true, Answers: "yes"},
		{Name: "b.ca", PointsHere: false, Answers: "yes"},
	}
	if len(state.RedirectDomains) != 2 || state.RedirectDomains[0] != want[0] || state.RedirectDomains[1] != want[1] {
		t.Errorf("redirect domains = %+v, want %+v", state.RedirectDomains, want)
	}
	if state.Certificate == nil || strings.Join(state.Certificate.Names, " ") != "example.com a.com *.example.com" ||
		state.Certificate.NotAfter != lastDay.UTC().Format(time.RFC3339) {
		t.Errorf("certificate = %+v", state.Certificate)
	}

	// A redirect domain that answers something else, and one that cannot be reached.
	s.redirects["a.com"] = [2]string{"301", "https://elsewhere.example/t8k-check"}
	delete(s.redirects, "b.ca")
	state, _ = s.domains.State()
	if got := state.RedirectDomains[0]; got.Answers != "no" || got.Detail != "HTTP 301 to https://elsewhere.example/t8k-check" {
		t.Errorf("a redirect sent elsewhere = %+v", got)
	}
	if got := state.RedirectDomains[1]; got.Answers != "unreachable" {
		t.Errorf("a redirect that cannot be reached = %+v", got)
	}

	// A site.env of before the redirect line, and no challenge domain, no certificate.
	s = newDomainsTestSite(t, "PORT=20001\nT8K_DOMAIN=example.com\n")
	state, err = s.domains.State()
	if err != nil {
		t.Fatal(err)
	}
	if len(state.RedirectDomains) != 0 || state.RedirectDomains == nil || state.ChallengeDomain != "" || state.Certificate != nil {
		t.Errorf("a site of before = %+v", state)
	}
	if b, _ := json.Marshal(state); !strings.Contains(string(b), `"redirectDomains":[]`) {
		t.Errorf("an empty list is not written as a list: %s", b)
	}
}

// Where no job could run, every call says "unavailable": a site with no site.env, and an
// install outside <T8KHome>/sites (a developer copy).
func TestDomainsUnavailable(t *testing.T) {
	check := func(name string, s *domainsTestSite) {
		t.Helper()
		if _, err := s.domains.State(); !errors.Is(err, ErrDomainsUnavailable) {
			t.Errorf("%s: State: %v", name, err)
		}
		if _, err := s.domains.Lookup([]string{"a.com"}); !errors.Is(err, ErrDomainsUnavailable) {
			t.Errorf("%s: Lookup: %v", name, err)
		}
		if _, err := s.domains.Queue(DomainsActionCheck, []string{"a.com"}); !errors.Is(err, ErrDomainsUnavailable) {
			t.Errorf("%s: Queue: %v", name, err)
		}
		if _, err := s.domains.Job("JOB"); !errors.Is(err, ErrDomainsUnavailable) {
			t.Errorf("%s: Job: %v", name, err)
		}
	}
	check("no site.env", newDomainsTestSite(t, ""))
	check("a domain that is no hostname", newDomainsTestSite(t, "T8K_DOMAIN=not a host\n"))

	s := newDomainsTestSite(t, siteEnvWithRedirects)
	T8KHome = filepath.Join(s.home, "elsewhere")
	check("an install outside the sites folder", s)
}

func TestDomainsLookup(t *testing.T) {
	s := newDomainsTestSite(t, siteEnvWithRedirects)
	mustWrite(t, ServerEnvFile, "T8K_CHALLENGE_DOMAIN=tractstack.com\n")
	s.addresses["here.org"] = []string{"203.0.113.10"}
	s.addresses["www.here.org"] = []string{"2001:db8::10"}
	s.addresses["away.org"] = []string{"198.51.100.7"}
	s.addresses["half.org"] = []string{"203.0.113.10", "198.51.100.7"}
	records := map[string]string{"_acme-challenge.here.org.": "_acme-challenge.TractStack.com.", "_acme-challenge.away.org.": "_acme-challenge.somewhere-else.net."}
	dnsResolvers = func() []string { return []string{startTestResolver(t, records)} }

	got, err := s.domains.Lookup([]string{"here.org", "away.org", "half.org", "nowhere.org", "Bad_Name", "www.example.com", "a.com"})
	if err != nil {
		t.Fatal(err)
	}
	byName := map[string]DomainsLookup{}
	for _, l := range got {
		byName[l.Name] = l
	}
	if len(got) != 7 || got[0].Name != "here.org" {
		t.Fatalf("lookups come back in the order asked: %+v", got)
	}
	here := byName["here.org"]
	if here.Fault != "" || !here.PointsHere || !here.WWW || here.Wildcard || !here.RecordOK ||
		here.RecordWanted != "_acme-challenge.tractstack.com" || here.RecordFound != "_acme-challenge.tractstack.com" ||
		strings.Join(here.AddressesWanted, " ") != "2001:db8::10 203.0.113.10" || strings.Join(here.AddressesFound, " ") != "203.0.113.10" {
		t.Errorf("here.org = %+v", here)
	}
	if away := byName["away.org"]; away.PointsHere || away.RecordOK || away.RecordFound != "_acme-challenge.somewhere-else.net" {
		t.Errorf("away.org = %+v", away)
	}
	if half := byName["half.org"]; half.PointsHere {
		t.Errorf("a name with one foreign address points here: %+v", half)
	}
	if nowhere := byName["nowhere.org"]; nowhere.PointsHere || nowhere.RecordFound != "" || nowhere.RecordOK || nowhere.RecordError != "" || nowhere.AddressesFound == nil {
		t.Errorf("nowhere.org = %+v", nowhere)
	}
	if bad := byName["Bad_Name"]; !strings.Contains(bad.Fault, "is not a hostname") {
		t.Errorf("Bad_Name = %+v", bad)
	}
	if www := byName["www.example.com"]; !strings.Contains(www.Fault, "already redirects to example.com") {
		t.Errorf("www.example.com = %+v", www)
	}
	// A name the site already has is looked up, not refused as taken.
	if has := byName["a.com"]; has.Fault != "" {
		t.Errorf("a name the site has = %+v", has)
	}

	// No resolver answers: said as that, not as "no record".
	dnsResolvers = func() []string { return []string{"127.0.0.1:1"} }
	got, _ = s.domains.Lookup([]string{"here.org"})
	if got[0].RecordError == "" || got[0].RecordOK {
		t.Errorf("no resolver: %+v", got[0])
	}

	// A server with no challenge domain offers no record.
	os.Remove(ServerEnvFile)
	got, _ = s.domains.Lookup([]string{"here.org"})
	if got[0].RecordWanted != "" || got[0].RecordError != "" {
		t.Errorf("no challenge domain: %+v", got[0])
	}

	var invalid *ErrDomainsInvalid
	if _, err := s.domains.Lookup(nil); !errors.As(err, &invalid) {
		t.Errorf("no names: %v", err)
	}
	if _, err := s.domains.Lookup(make([]string, 21)); !errors.As(err, &invalid) {
		t.Errorf("too many names: %v", err)
	}
}

// startTestResolver answers CNAME questions from records (keys and values end in a dot)
// over UDP on a loopback port, and returns its address.
func startTestResolver(t *testing.T, records map[string]string) string {
	t.Helper()
	conn, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	go func() {
		buf := make([]byte, 1500)
		for {
			n, addr, err := conn.ReadFrom(buf)
			if err != nil {
				return
			}
			var query dnsmessage.Message
			if query.Unpack(buf[:n]) != nil || len(query.Questions) != 1 {
				continue
			}
			question := query.Questions[0]
			answer := dnsmessage.Message{
				Header:    dnsmessage.Header{ID: query.Header.ID, Response: true, RecursionAvailable: true},
				Questions: query.Questions,
			}
			if target, ok := records[strings.ToLower(question.Name.String())]; ok && question.Type == dnsmessage.TypeCNAME {
				answer.Answers = []dnsmessage.Resource{{
					Header: dnsmessage.ResourceHeader{Name: question.Name, Type: dnsmessage.TypeCNAME, Class: dnsmessage.ClassINET, TTL: 60},
					Body:   &dnsmessage.CNAMEResource{CNAME: dnsmessage.MustNewName(target)},
				}}
			} else {
				answer.Header.RCode = dnsmessage.RCodeNameError
			}
			if packed, err := answer.Pack(); err == nil {
				conn.WriteTo(packed, addr)
			}
		}
	}()
	return conn.LocalAddr().String()
}

// The one CNAME question, asked directly: a record, no record, and no resolver.
func TestLookupCNAMERecord(t *testing.T) {
	prev := dnsResolvers
	t.Cleanup(func() { dnsResolvers = prev })
	resolver := startTestResolver(t, map[string]string{"_acme-challenge.example.org.": "_acme-challenge.Tractstack.COM."})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	dnsResolvers = func() []string { return []string{resolver} }
	if got, err := lookupCNAMERecord(ctx, "_acme-challenge.example.org"); err != nil || got != "_acme-challenge.tractstack.com" {
		t.Errorf("a record: %q, %v", got, err)
	}
	if got, err := lookupCNAMERecord(ctx, "_acme-challenge.none.org"); err != nil || got != "" {
		t.Errorf("no record: %q, %v", got, err)
	}
	// The first resolver cannot be reached: the next one is asked.
	dnsResolvers = func() []string { return []string{"127.0.0.1:1", resolver} }
	if got, err := lookupCNAMERecord(ctx, "_acme-challenge.example.org"); err != nil || got != "_acme-challenge.tractstack.com" {
		t.Errorf("the second resolver: %q, %v", got, err)
	}
	dnsResolvers = func() []string { return []string{"127.0.0.1:1"} }
	if _, err := lookupCNAMERecord(ctx, "_acme-challenge.example.org"); !errors.Is(err, errNoResolver) {
		t.Errorf("no resolver: %v", err)
	}
	dnsResolvers = func() []string { return nil }
	if _, err := lookupCNAMERecord(ctx, "_acme-challenge.example.org"); !errors.Is(err, errNoResolver) {
		t.Errorf("no resolver configured: %v", err)
	}
}

func TestDomainsQueue(t *testing.T) {
	s := newDomainsTestSite(t, siteEnvWithRedirects)
	now := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)
	rebuildNow = func() time.Time { return now }

	var invalid *ErrDomainsInvalid
	for name, call := range map[string]func() (string, error){
		"an unknown action":       func() (string, error) { return s.domains.Queue("promote-everything", []string{"a.com"}) },
		"a check of nothing":      func() (string, error) { return s.domains.Queue(DomainsActionCheck, nil) },
		"a check of no hostname":  func() (string, error) { return s.domains.Queue(DomainsActionCheck, []string{"Bad_Name"}) },
		"a set of no hostname":    func() (string, error) { return s.domains.Queue(DomainsActionSet, []string{"a.com", "--rewrite-nginx"}) },
		"a set of the domain":     func() (string, error) { return s.domains.Queue(DomainsActionSet, []string{"example.com"}) },
		"a set of a name twice":   func() (string, error) { return s.domains.Queue(DomainsActionSet, []string{"c.org", "c.org"}) },
		"a set of too many names": func() (string, error) { return s.domains.Queue(DomainsActionSet, make([]string, 21)) },
		// A promote names exactly one name, and that name is a redirect domain of the site.
		"a promote of no name":             func() (string, error) { return s.domains.Queue(DomainsActionPromote, nil) },
		"a promote of two names":           func() (string, error) { return s.domains.Queue(DomainsActionPromote, []string{"a.com", "b.ca"}) },
		"a promote of a stranger":          func() (string, error) { return s.domains.Queue(DomainsActionPromote, []string{"c.org"}) },
		"a promote of the domain itself":   func() (string, error) { return s.domains.Queue(DomainsActionPromote, []string{"example.com"}) },
		"a promote of what is no hostname": func() (string, error) { return s.domains.Queue(DomainsActionPromote, []string{"a.com --built"}) },
	} {
		if id, err := call(); !errors.As(err, &invalid) || id != "" {
			t.Errorf("%s: %q, %v", name, id, err)
		}
	}
	if entries, _ := os.ReadDir(filepath.Join(s.base, "domain-jobs")); len(entries) != 0 {
		t.Errorf("a refused request left files: %v", entries)
	}
	if entries, _ := os.ReadDir(filepath.Join(s.home, "state")); len(entries) != 0 {
		t.Errorf("a refused request left a trigger: %v", entries)
	}

	id, err := s.domains.Queue(DomainsActionSet, []string{"a.com", "c.org"})
	if err != nil {
		t.Fatal(err)
	}
	request, _ := os.ReadFile(s.jobFile(id, ".json"))
	if string(request) != `{"action":"set","names":["a.com","c.org"],"queuedAt":"2026-12-24T12:00:00Z"}` {
		t.Errorf("the request file: %s", request)
	}
	trigger, _ := os.ReadFile(s.csvPath(id))
	if string(trigger) != "site=mysite,command=domains,job="+id+"\n" {
		t.Errorf("the trigger: %q", trigger)
	}

	// One job at a time: the second is refused with the first one's id, and so is the
	// state's job field set.
	var busy *ErrDomainsBusy
	if _, err := s.domains.Queue(DomainsActionCheck, []string{"a.com"}); !errors.As(err, &busy) || busy.JobID != id {
		t.Errorf("a second job: %v", err)
	}
	if state, _ := s.domains.State(); state.Job != id {
		t.Errorf("the state's job = %q, want %q", state.Job, id)
	}

	// A set of no names clears the list; nil is written as an empty list.
	mustWrite(t, s.jobFile(id, ".state.json"), `{"status":"succeeded","jobId":"`+id+`"}`)
	id2, err := s.domains.Queue(DomainsActionSet, nil)
	if err != nil {
		t.Fatal(err)
	}
	if request, _ := os.ReadFile(s.jobFile(id2, ".json")); !strings.Contains(string(request), `"names":[]`) {
		t.Errorf("a set of no names: %s", request)
	}

	// A promote of a redirect domain is queued like any other job.
	mustWrite(t, s.jobFile(id2, ".state.json"), `{"status":"succeeded","jobId":"`+id2+`"}`)
	id3, err := s.domains.Queue(DomainsActionPromote, []string{"b.ca"})
	if err != nil {
		t.Fatal(err)
	}
	if request, _ := os.ReadFile(s.jobFile(id3, ".json")); string(request) != `{"action":"promote","names":["b.ca"],"queuedAt":"2026-12-24T12:00:00Z"}` {
		t.Errorf("the promote's request: %s", request)
	}
	if job, err := s.domains.Job(id3); err != nil || job.Action != DomainsActionPromote {
		t.Errorf("the promote's job: %+v, %v", job, err)
	}
}

// The state says whether this install is a SaaS node: one that holds a provisioning secret.
func TestDomainsStateSaasNode(t *testing.T) {
	s := newDomainsTestSite(t, siteEnvWithRedirects)
	previous := config.ProvisioningSecret
	t.Cleanup(func() { config.ProvisioningSecret = previous })
	config.ProvisioningSecret = ""
	if state, err := s.domains.State(); err != nil || state.SaasNode {
		t.Errorf("no secret: %+v, %v", state, err)
	}
	config.ProvisioningSecret = "a-secret"
	if state, err := s.domains.State(); err != nil || !state.SaasNode {
		t.Errorf("a secret: %+v, %v", state, err)
	}
}

func TestDomainsJobAndDeadJobs(t *testing.T) {
	s := newDomainsTestSite(t, siteEnvWithRedirects)
	now := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)
	rebuildNow = func() time.Time { return now }
	heartbeat := HeartbeatPath()
	beat := func(age time.Duration) {
		mustWrite(t, heartbeat, "")
		when := now.Add(-age)
		if err := os.Chtimes(heartbeat, when, when); err != nil {
			t.Fatal(err)
		}
	}

	id, err := s.domains.Queue(DomainsActionCheck, []string{"a.com"})
	if err != nil {
		t.Fatal(err)
	}
	// Just queued, and no concierge at work: it is about to start.
	job, err := s.domains.Job(id)
	if err != nil || job.Status != "queued" || job.Waiting || job.Action != "check" || strings.Join(job.Names, " ") != "a.com" {
		t.Errorf("just queued: %+v, %v", job, err)
	}
	// Queued while the concierge is at work: it waits behind another job.
	beat(5 * time.Second)
	if job, _ = s.domains.Job(id); job.Status != "queued" || !job.Waiting {
		t.Errorf("queued behind another job: %+v", job)
	}
	// The script has started it.
	mustWrite(t, s.jobFile(id, ".state.json"), `{"status":"started","jobId":"`+id+`","phase":"ordering","startedAt":"2026-12-24T12:00:01Z"}`)
	mustWrite(t, s.jobFile(id, ".log"), "line one\nline two\n")
	job, _ = s.domains.Job(id)
	if job.Status != "started" || job.Phase != "ordering" || job.Waiting || job.LogTail != "line one\nline two" || job.StartedAt == "" {
		t.Errorf("started: %+v", job)
	}
	// It ends, with a result.
	mustWrite(t, s.jobFile(id, ".state.json"), `{"status":"succeeded","jobId":"`+id+`","result":[{"name":"a.com","ready":"yes"}]}`)
	job, _ = s.domains.Job(id)
	if job.Status != "succeeded" || string(job.Result) != `[{"name":"a.com","ready":"yes"}]` {
		t.Errorf("succeeded: %+v", job)
	}

	for _, bad := range []string{"", "../x", "a/b", "a.b", "nosuch"} {
		if _, err := s.domains.Job(bad); !errors.Is(err, ErrDomainsNotFound) {
			t.Errorf("Job(%q): %v", bad, err)
		}
	}

	// A job that nothing picked up: the trigger is still there after the window and the
	// concierge is not at work. It is marked failed, and its trigger is removed.
	os.Remove(heartbeat)
	id, err = s.domains.Queue(DomainsActionCheck, []string{"a.com"})
	if err != nil {
		t.Fatal(err)
	}
	now = now.Add(time.Minute)
	job, _ = s.domains.Job(id)
	if job.Status != "failed" || job.Message != rebuildNotPickedUpMsg {
		t.Errorf("never picked up: %+v", job)
	}
	if _, err := os.Stat(s.csvPath(id)); !os.IsNotExist(err) {
		t.Error("the trigger of a failed job was left behind")
	}
	// It no longer blocks the next job.
	id, err = s.domains.Queue(DomainsActionCheck, []string{"a.com"})
	if err != nil {
		t.Fatalf("a job after a dead one: %v", err)
	}
	// Its trigger is gone and nothing started it.
	os.Remove(s.csvPath(id))
	now = now.Add(time.Minute)
	if job, _ = s.domains.Job(id); job.Status != "failed" || job.Message != rebuildTriggerLostMsg {
		t.Errorf("trigger lost: %+v", job)
	}
	// Started, and then the concierge stopped.
	id, _ = s.domains.Queue(DomainsActionSet, []string{"a.com"})
	mustWrite(t, s.jobFile(id, ".state.json"), `{"status":"started","jobId":"`+id+`","phase":"ordering"}`)
	beat(5 * time.Second)
	if job, _ = s.domains.Job(id); job.Status != "started" {
		t.Errorf("started with a live concierge: %+v", job)
	}
	beat(2 * time.Minute)
	if job, _ = s.domains.Job(id); job.Status != "failed" || job.Message != rebuildInterruptedMsg {
		t.Errorf("interrupted: %+v", job)
	}
}

// Old jobs that have ended are deleted with their state and log; the newest are kept.
func TestDomainsPrunesOldJobs(t *testing.T) {
	s := newDomainsTestSite(t, siteEnvWithRedirects)
	base := time.Now().Add(-time.Hour)
	for i := 0; i < 25; i++ {
		id := "OLD" + string(rune('A'+i))
		for _, suffix := range []string{".json", ".state.json", ".log"} {
			content := `{"action":"check","names":["a.com"]}`
			if suffix == ".state.json" {
				content = `{"status":"succeeded"}`
			}
			mustWrite(t, s.jobFile(id, suffix), content)
		}
		when := base.Add(time.Duration(i) * time.Second)
		if err := os.Chtimes(s.jobFile(id, ".json"), when, when); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.domains.Queue(DomainsActionCheck, []string{"a.com"}); err != nil {
		t.Fatal(err)
	}
	requests, _ := filepath.Glob(filepath.Join(s.base, "domain-jobs", "OLD*.json"))
	kept := 0
	for _, r := range requests {
		if !strings.HasSuffix(r, ".state.json") {
			kept++
		}
	}
	if kept != domainsJobsKept-1 {
		t.Errorf("%d old jobs kept beside the new one, want %d", kept, domainsJobsKept-1)
	}
	for _, gone := range []string{"OLDA", "OLDF"} {
		for _, suffix := range []string{".json", ".state.json", ".log"} {
			if _, err := os.Stat(s.jobFile(gone, suffix)); !os.IsNotExist(err) {
				t.Errorf("%s%s was not pruned", gone, suffix)
			}
		}
	}
	if _, err := os.Stat(s.jobFile("OLDY", ".log")); err != nil {
		t.Errorf("the newest old job was pruned: %v", err)
	}
	_ = config.BackendPath
}

// tenantDomainsSite is a multi-tenant install at example.com whose site has redirect
// domains a.com and b.ca.
func tenantDomainsSite(t *testing.T) *domainsTestSite {
	t.Helper()
	s := newDomainsTestSite(t, siteEnvWithRedirects)
	previous := config.EnableMultiTenant
	config.EnableMultiTenant = true
	t.Cleanup(func() { config.EnableMultiTenant = previous })
	now := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)
	rebuildNow = func() time.Time { return now }
	return s
}

// A tenant's main admin sees their own tenant's names, never the site's or another's.
func TestDomainsStateForATenant(t *testing.T) {
	s := tenantDomainsSite(t)
	config.ProvisioningSecret = "a-secret"
	t.Cleanup(func() { config.ProvisioningSecret = "" })

	// No record: the tenant is at its first address, with nothing of its own.
	state, err := s.domains.StateFor("acme")
	if err != nil {
		t.Fatal(err)
	}
	if state.Domain != "acme.example.com" || len(state.RedirectDomains) != 0 || state.Tenant != "acme" || state.FirstAddress != "acme.example.com" ||
		state.MultiTenant || state.SaasNode || state.Certificate != nil {
		t.Errorf("a tenant with no record: %+v", state)
	}
	// Where a name has to point is where the install points.
	if !slices.Equal(state.Addresses, []string{"2001:db8::10", "203.0.113.10"}) {
		t.Errorf("addresses = %v", state.Addresses)
	}

	// On a domain of its own, with its first address redirecting.
	mustWrite(t, TenantDomainsPath(config.BackendPath, "acme"), "T8K_DOMAIN=customer.com\nT8K_REDIRECT_DOMAINS=acme.example.com,old.net\nT8K_CERT_NAME=customer.com\n")
	writeTestCertificate(t, TenantCertificatePath(config.BackendPath, "acme"), time.Now().Add(60*24*time.Hour), "customer.com", "*.customer.com", "old.net", "*.old.net")
	s.addresses["old.net"] = []string{"203.0.113.10"}
	s.redirects["old.net"] = [2]string{"301", "https://customer.com/t8k-check"}
	s.redirects["acme.example.com"] = [2]string{"301", "https://customer.com/t8k-check"}
	state, err = s.domains.StateFor("acme")
	if err != nil {
		t.Fatal(err)
	}
	if state.Domain != "customer.com" || len(state.RedirectDomains) != 2 || state.RedirectDomains[0].Name != "acme.example.com" ||
		state.RedirectDomains[0].Answers != "yes" || state.RedirectDomains[1].Name != "old.net" || !state.RedirectDomains[1].PointsHere {
		t.Errorf("a tenant on its own domain: %+v", state)
	}
	if state.Certificate == nil || !slices.Contains(state.Certificate.Names, "*.customer.com") {
		t.Errorf("the tenant's certificate: %+v", state.Certificate)
	}

	// The site's own admin still sees the site; another tenant sees itself.
	if state, _ = s.domains.StateFor("default"); state.Domain != "example.com" || len(state.RedirectDomains) != 2 || state.Tenant != "" || !state.MultiTenant || !state.SaasNode {
		t.Errorf("the site's own state: %+v", state)
	}
	if state, _ = s.domains.StateFor("beta"); state.Domain != "beta.example.com" || len(state.RedirectDomains) != 0 {
		t.Errorf("another tenant's state: %+v", state)
	}

	// No tenants on a single-tenant install, and no tenant whose id is a path.
	if _, err := s.domains.StateFor("../other"); !errors.Is(err, ErrDomainsUnavailable) {
		t.Errorf("a tenant that is no id: %v", err)
	}
	config.EnableMultiTenant = false
	if _, err := s.domains.StateFor("acme"); !errors.Is(err, ErrDomainsUnavailable) {
		t.Errorf("a tenant of a single-tenant install: %v", err)
	}
}

// A tenant's jobs name the tenant, from the signed-in admin's own tenant; one job at a
// time for the whole install; a job is seen only by whose it is.
func TestDomainsJobsForATenant(t *testing.T) {
	s := tenantDomainsSite(t)
	var invalid *ErrDomainsInvalid

	// What a tenant may not have: the site's names, another tenant's place, a bad name.
	for name, names := range map[string][]string{
		"the install's domain":              {"example.com"},
		"another tenant's place":            {"beta.example.com"},
		"its own first address":             {"acme.example.com"},
		"a made-up place under the install": {"shop.example.com"},
		"no hostname":                       {"Bad_Name"},
		"a name twice":                      {"old.net", "old.net"},
	} {
		if id, err := s.domains.QueueFor("acme", DomainsActionSet, names); !errors.As(err, &invalid) || id != "" {
			t.Errorf("%s: %q, %v", name, id, err)
		}
	}
	lookups, err := s.domains.LookupFor("acme", []string{"shop.example.com", "old.net"})
	if err != nil || !strings.Contains(lookups[0].Fault, "is under example.com, which is the site's own") || lookups[1].Fault != "" {
		t.Errorf("a tenant's lookup: %+v, %v", lookups, err)
	}
	// A name of the site's is no redirect domain of the tenant's to promote.
	if _, err := s.domains.QueueFor("acme", DomainsActionPromote, []string{"a.com"}); !errors.As(err, &invalid) {
		t.Errorf("promoting the site's redirect domain as a tenant: %v", err)
	}

	id, err := s.domains.QueueFor("acme", DomainsActionSet, []string{"old.net"})
	if err != nil {
		t.Fatal(err)
	}
	if request, _ := os.ReadFile(s.jobFile(id, ".json")); string(request) != `{"action":"set","names":["old.net"],"queuedAt":"2026-12-24T12:00:00Z","tenant":"acme"}` {
		t.Errorf("the tenant's request: %s", request)
	}

	// The job is acme's: acme sees it; the site's admin and beta do not, and are told
	// only that something is in the way.
	if job, err := s.domains.JobFor("acme", id); err != nil || job.Action != DomainsActionSet {
		t.Errorf("acme reading its job: %+v, %v", job, err)
	}
	for _, other := range []string{"default", "", "beta"} {
		if _, err := s.domains.JobFor(other, id); !errors.Is(err, ErrDomainsNotFound) {
			t.Errorf("%q reading acme's job: %v", other, err)
		}
		var busy *ErrDomainsBusy
		if _, err := s.domains.QueueFor(other, DomainsActionCheck, []string{"new.io"}); !errors.As(err, &busy) || busy.JobID != "" {
			t.Errorf("%q queueing while acme's job runs: %v", other, err)
		}
		if state, _ := s.domains.StateFor(other); state.Job != "" {
			t.Errorf("%q is shown acme's job: %q", other, state.Job)
		}
	}
	var busy *ErrDomainsBusy
	if _, err := s.domains.QueueFor("acme", DomainsActionCheck, []string{"new.io"}); !errors.As(err, &busy) || busy.JobID != id {
		t.Errorf("acme queueing while its own job runs: %v", err)
	}
	if state, _ := s.domains.StateFor("acme"); state.Job != id {
		t.Errorf("acme's state names job %q, want %q", state.Job, id)
	}

	// On its own domain the first address may be in the list it sends back: it stays.
	mustWrite(t, s.jobFile(id, ".state.json"), `{"status":"succeeded","jobId":"`+id+`"}`)
	mustWrite(t, TenantDomainsPath(config.BackendPath, "acme"), "T8K_DOMAIN=customer.com\nT8K_REDIRECT_DOMAINS=acme.example.com,old.net\n")
	id2, err := s.domains.QueueFor("acme", DomainsActionSet, []string{"acme.example.com", "old.net", "more.org"})
	if err != nil {
		t.Fatalf("a list with the first address: %v", err)
	}
	// And it can be promoted back to.
	mustWrite(t, s.jobFile(id2, ".state.json"), `{"status":"succeeded","jobId":"`+id2+`"}`)
	id3, err := s.domains.QueueFor("acme", DomainsActionPromote, []string{"acme.example.com"})
	if err != nil {
		t.Fatalf("promoting back to the first address: %v", err)
	}
	if request, _ := os.ReadFile(s.jobFile(id3, ".json")); !strings.Contains(string(request), `"action":"promote","names":["acme.example.com"]`) || !strings.Contains(string(request), `"tenant":"acme"`) {
		t.Errorf("the promote's request: %s", request)
	}

	// The site's own job has no tenant in it, as before.
	mustWrite(t, s.jobFile(id3, ".state.json"), `{"status":"succeeded","jobId":"`+id3+`"}`)
	id4, err := s.domains.QueueFor("default", DomainsActionCheck, []string{"new.io"})
	if err != nil {
		t.Fatal(err)
	}
	if request, _ := os.ReadFile(s.jobFile(id4, ".json")); strings.Contains(string(request), "tenant") {
		t.Errorf("the site's request names a tenant: %s", request)
	}
	if _, err := s.domains.JobFor("acme", id4); !errors.Is(err, ErrDomainsNotFound) {
		t.Errorf("acme reading the site's job: %v", err)
	}
}

// The domain a customer named when they ordered is a note in the tenant's own
// configuration folder. A name that is no hostname, or is where the tenant is set up
// anyway, is not noted.
func TestSaveWantedDomain(t *testing.T) {
	s := newDomainsTestSite(t, siteEnvWithRedirects)
	for _, tenantID := range []string{"default", "acme"} {
		if err := SaveWantedDomain(tenantID, " Customer.COM ", tenantID+".example.com"); err != nil {
			t.Fatal(err)
		}
		note, err := os.ReadFile(WantedDomainPath(config.BackendPath, tenantID))
		if err != nil || string(note) != "customer.com\n" {
			t.Errorf("tenant %s: the note is %q, %v", tenantID, note, err)
		}
		if got, want := WantedDomainPath(config.BackendPath, tenantID), filepath.Join(config.BackendPath, "config", tenantID, "wanted-domain"); got != want {
			t.Errorf("the note's place: %s, want %s", got, want)
		}
	}
	for name, wanted := range map[string]string{
		"nothing asked for":         "",
		"no hostname":               "not a domain",
		"a path":                    "customer.com/x",
		"one label":                 "customer",
		"where it is set up anyway": "beta.example.com",
	} {
		if err := SaveWantedDomain("beta", wanted, "beta.example.com"); err != nil {
			t.Errorf("%s: %v", name, err)
		}
		if _, err := os.Stat(WantedDomainPath(config.BackendPath, "beta")); !os.IsNotExist(err) {
			t.Errorf("%s: a note was written", name)
		}
	}
	_ = s
}

// The domains state offers the wanted domain until it is the domain: "asked" while it
// is no name of the site, "added" once it is a redirect domain. The note goes when the
// name has become the domain, or when the admin says they do not want it.
func TestDomainsWantedDomain(t *testing.T) {
	s := tenantDomainsSite(t)
	note := func(tenantID string) string {
		data, _ := os.ReadFile(WantedDomainPath(config.BackendPath, tenantID))
		return string(data)
	}

	// No note: nothing is offered, to the site or to a tenant.
	for _, tenantID := range []string{"default", "acme"} {
		if state, err := s.domains.StateFor(tenantID); err != nil || state.WantedDomain != "" || state.WantedState != "" {
			t.Errorf("%s with no note: %+v, %v", tenantID, state, err)
		}
	}

	// The site's own (a dedicated customer is tenant default of their install).
	mustWrite(t, WantedDomainPath(config.BackendPath, "default"), "customer.com\n")
	if state, _ := s.domains.StateFor("default"); state.WantedDomain != "customer.com" || state.WantedState != WantedAsked {
		t.Errorf("asked: %+v", state)
	}
	// It is the site's note, not a tenant's.
	if state, _ := s.domains.StateFor("acme"); state.WantedDomain != "" {
		t.Errorf("a tenant is offered the site's wanted domain: %+v", state)
	}
	// Once it is a redirect domain it is ready to be made the domain.
	mustWrite(t, WantedDomainPath(config.BackendPath, "default"), "a.com\n")
	if state, _ := s.domains.StateFor("default"); state.WantedDomain != "a.com" || state.WantedState != WantedAdded {
		t.Errorf("added: %+v", state)
	}
	// Once it is the domain there is nothing left to offer, and the note goes.
	mustWrite(t, WantedDomainPath(config.BackendPath, "default"), "example.com\n")
	if state, _ := s.domains.StateFor("default"); state.WantedDomain != "" || state.WantedState != "" {
		t.Errorf("the domain itself: %+v", state)
	}
	if note("default") != "" {
		t.Errorf("the note is still there: %q", note("default"))
	}

	// A tenant's own, through the same three states.
	mustWrite(t, WantedDomainPath(config.BackendPath, "acme"), "customer.com\n")
	if state, _ := s.domains.StateFor("acme"); state.WantedDomain != "customer.com" || state.WantedState != WantedAsked {
		t.Errorf("a tenant, asked: %+v", state)
	}
	mustWrite(t, TenantDomainsPath(config.BackendPath, "acme"), "T8K_DOMAIN=acme.example.com\nT8K_REDIRECT_DOMAINS=customer.com\nT8K_CERT_NAME=customer.com\n")
	if state, _ := s.domains.StateFor("acme"); state.WantedState != WantedAdded {
		t.Errorf("a tenant, added: %+v", state)
	}
	mustWrite(t, TenantDomainsPath(config.BackendPath, "acme"), "T8K_DOMAIN=customer.com\nT8K_REDIRECT_DOMAINS=acme.example.com\nT8K_CERT_NAME=customer.com\n")
	if state, _ := s.domains.StateFor("acme"); state.WantedDomain != "" || note("acme") != "" {
		t.Errorf("a tenant on the domain it asked for: %+v, note %q", state, note("acme"))
	}

	// "I don't want it": the note goes, and nothing else changes. Again is no error.
	mustWrite(t, WantedDomainPath(config.BackendPath, "default"), "a.com\n")
	mustWrite(t, WantedDomainPath(config.BackendPath, "beta"), "beta-wants.org\n")
	siteEnv, _ := os.ReadFile(filepath.Join(s.base, "site.env"))
	for run := 1; run <= 2; run++ {
		if err := s.domains.ForgetWanted("default"); err != nil {
			t.Fatalf("run %d: %v", run, err)
		}
	}
	if state, _ := s.domains.StateFor("default"); state.WantedDomain != "" || len(state.RedirectDomains) != 2 {
		t.Errorf("after declining: %+v", state)
	}
	if after, _ := os.ReadFile(filepath.Join(s.base, "site.env")); string(after) != string(siteEnv) {
		t.Error("declining changed site.env")
	}
	// One owner's "no" is not another's.
	if note("beta") != "beta-wants.org\n" {
		t.Errorf("the site's admin declining took beta's note: %q", note("beta"))
	}
	if err := s.domains.ForgetWanted("beta"); err != nil || note("beta") != "" {
		t.Errorf("beta declining: %v, note %q", err, note("beta"))
	}
	// A note that holds something else than a name is offered to nobody.
	mustWrite(t, WantedDomainPath(config.BackendPath, "default"), "<script>\n")
	if state, _ := s.domains.StateFor("default"); state.WantedDomain != "" {
		t.Errorf("a note that is no name is offered: %+v", state)
	}
}
