package services

import (
	"context"
	"crypto/rand"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/observability/logging"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/security"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/utilities"
	"github.com/AtRiskMedia/tractstack-go/pkg/config"
)

// A site has one domain, where its pages and its Go server answer, and any number of
// redirect domains, which only send the visitor to the domain. The installer and
// t8k-domains.sh record both in the site's site.env.
//
// The Go server cannot change them: certificates and nginx are root's, and it runs as
// t8k in a box. What it does here is read the site's names, look DNS records up for the
// main admin while they set a name up, and queue a job. A job is a request file in the
// site's own folder and a trigger for the build concierge, which runs t8k-domains.sh as
// root for that one job. That script trusts nothing in the request: every name passes
// the checks a name typed at a terminal passes. The script writes the job's state and
// log beside the request, where this service reads them.

const (
	domainsMaxNames    = 20
	domainsJobsKept    = 20
	domainsLookupLimit = 5 * time.Second

	DomainsActionCheck = "check"
	DomainsActionSet   = "set"
	// A redirect domain becomes the site's domain; the old domain becomes a redirect domain.
	DomainsActionPromote = "promote"

	domainsStatusQueued    = "queued"
	domainsStatusStarted   = "started"
	domainsStatusSucceeded = "succeeded"
	domainsStatusFailed    = "failed"
)

var (
	ErrDomainsUnavailable = errors.New("domains unavailable")
	ErrDomainsNotFound    = errors.New("domains job not found")
)

// ErrDomainsBusy is returned when a domains job of this site is queued or running.
type ErrDomainsBusy struct {
	JobID string
}

func (e *ErrDomainsBusy) Error() string {
	return fmt.Sprintf("domains busy: %s", e.JobID)
}

// ErrDomainsInvalid is returned for a request that cannot be queued; Message is for the
// person who made it.
type ErrDomainsInvalid struct {
	Message string
}

func (e *ErrDomainsInvalid) Error() string {
	return e.Message
}

// ServerEnvFile holds the settings of the server that are not a site's, written by the
// installer and t8k-domains.sh and readable by all: the challenge domain is one. A
// variable so tests can point it at a temp file.
var ServerEnvFile = "/etc/t8k/server.env"

// domainsMu serialises everything that reads or settles this install's domains jobs. It
// is per process, which is per install.
var domainsMu sync.Mutex

var (
	hostnamePattern    = regexp.MustCompile(`^([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)*[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)
	domainsJobIDFormat = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)
)

// ValidHostname is the installer's valid_hostname: lowercase letters, digits, "-" and
// ".", no part starting or ending with "-", at most 253 characters.
func ValidHostname(name string) bool {
	return name != "" && len(name) <= 253 && hostnamePattern.MatchString(name)
}

// RedirectNamesFault says why a list of redirect domains cannot be this site's, in one
// sentence, or "" when it can as far as this server can tell: every name is a hostname,
// none is named twice, and none is a name the site already answers. The texts are the
// installer's redirect_names_fault's. Whether a name belongs to another site of the
// same server is judged only by root, in the job: no site's box sees another site.
func RedirectNamesFault(domain string, multiTenant bool, names []string) string {
	seen := map[string]bool{}
	for _, name := range names {
		switch {
		case !ValidHostname(name):
			return fmt.Sprintf("'%s' is not a hostname: lowercase letters, digits, '-' and '.' only.", name)
		case seen[name]:
			return fmt.Sprintf("'%s' is named twice.", name)
		case name == domain:
			return fmt.Sprintf("'%s' is the site's own domain: there is nothing to redirect.", name)
		case name == "www."+domain:
			return fmt.Sprintf("'%s' already redirects to %s: every site answers www of its domain.", name, domain)
		case multiTenant && strings.HasSuffix(name, "."+domain):
			return fmt.Sprintf("'%s' is under %s, where this multi-tenant site's tenants live.", name, domain)
		}
		seen[name] = true
	}
	return ""
}

// DomainsCertificate is what the site's certificate holds.
type DomainsCertificate struct {
	Names    []string `json:"names"`
	NotAfter string   `json:"notAfter"`
}

// DomainsRedirect is one redirect domain of the site as it is now. A redirect domain is
// added "DNS only" and may be put behind a proxy afterwards, so it is judged by whether
// it answers, not by its addresses: PointsHere only says which of the two it is.
type DomainsRedirect struct {
	Name       string `json:"name"`
	PointsHere bool   `json:"pointsHere"`
	// Answers is "yes" (asked through its own name it gives 301 to the domain), "no"
	// (it answers something else; Detail says what), or "unreachable" (no connection
	// from this server, which is not held against it).
	Answers string `json:"answers"`
	Detail  string `json:"detail,omitempty"`
}

// DomainsState is the site's names as the server has them.
type DomainsState struct {
	Domain          string              `json:"domain"`
	RedirectDomains []DomainsRedirect   `json:"redirectDomains"`
	MultiTenant     bool                `json:"multiTenant"`
	ChallengeDomain string              `json:"challengeDomain"`
	Addresses       []string            `json:"addresses"`
	Certificate     *DomainsCertificate `json:"certificate,omitempty"`
	Job             string              `json:"job,omitempty"`
	// SaasNode: this install takes orders from a hub, which names it by its domain.
	SaasNode bool `json:"saasNode"`
	// Tenant and FirstAddress are set when the state is one tenant's, on a multi-tenant
	// install: the tenant, and <tenant>.<the install's domain>, where it began. When the
	// tenant's domain is another, its first address is a redirect domain that stays.
	Tenant       string `json:"tenant,omitempty"`
	FirstAddress string `json:"firstAddress,omitempty"`
	// NeedsStarter: the site is on the free plan, which comes with no domain of its own.
	// All it may do is go back to its first address.
	NeedsStarter bool `json:"needsStarter,omitempty"`
	// WantedDomain is the domain the customer named when they ordered, while it is not
	// yet the domain. WantedState is "asked" when it is no name of the site yet, and
	// "added" when it is a redirect domain, ready to be made the domain.
	WantedDomain string `json:"wantedDomain,omitempty"`
	WantedState  string `json:"wantedState,omitempty"`
}

// Wanted states.
const (
	WantedAsked = "asked"
	WantedAdded = "added"
)

// noteTenant is the tenant whose configuration folder holds an owner's note: the
// site's own is the default tenant's.
func (o domainsOwner) noteTenant() string {
	if o.Tenant == "" {
		return "default"
	}
	return o.Tenant
}

// SaveWantedDomain notes the domain a customer named when they ordered, for a tenant
// that is being set up at domain. A name that is no hostname, or is where the tenant is
// set up anyway, is not noted.
func SaveWantedDomain(tenantID, wanted, domain string) error {
	wanted = strings.ToLower(strings.TrimSpace(wanted))
	if wanted == "" || wanted == domain || !ValidHostname(wanted) || !strings.Contains(wanted, ".") {
		return nil
	}
	return utilities.WriteFileAtomic(WantedDomainPath(config.BackendPath, tenantID), []byte(wanted+"\n"), 0o644)
}

// readWantedDomain returns the noted name, or "".
func readWantedDomain(tenantID string) string {
	data, err := os.ReadFile(WantedDomainPath(config.BackendPath, tenantID))
	if err != nil {
		return ""
	}
	name := strings.TrimSpace(string(data))
	if !ValidHostname(name) {
		return ""
	}
	return name
}

// forgetWantedDomain takes the note away: the name has become the domain, or the admin
// said they do not want it. No note is no error.
func forgetWantedDomain(tenantID string) error {
	err := os.Remove(WantedDomainPath(config.BackendPath, tenantID))
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

// ForgetWanted is the admin saying they do not want the domain they named when they
// ordered. It changes nothing else: a name that is already a redirect domain stays one.
func (s *DomainsService) ForgetWanted(tenantID string) error {
	if !s.available() {
		return ErrDomainsUnavailable
	}
	o, err := s.owner(tenantID)
	if err != nil {
		return err
	}
	return forgetWantedDomain(o.noteTenant())
}

// domainsOwner is whose names a request is about: the site itself, or one tenant of a
// multi-tenant install.
type domainsOwner struct {
	// Tenant is empty for the site.
	Tenant string
	// Install is the install's own domain: where a name has to point.
	Install   string
	Domain    string
	Redirects []string
	// First is a tenant's first address; empty for the site.
	First string
}

// owner reads whose names a request is about. tenantID is the signed-in admin's tenant:
// "default", or none, is the site itself.
func (s *DomainsService) owner(tenantID string) (domainsOwner, error) {
	install, redirects := readSiteNames()
	if tenantID == "" || tenantID == "default" {
		return domainsOwner{Install: install, Domain: install, Redirects: redirects}, nil
	}
	if !config.EnableMultiTenant || !siteID.MatchString(tenantID) || install == "" {
		return domainsOwner{}, ErrDomainsUnavailable
	}
	o := domainsOwner{Tenant: tenantID, Install: install, First: tenantID + "." + install}
	o.Domain = o.First
	if data, err := os.ReadFile(TenantDomainsPath(config.BackendPath, tenantID)); err == nil {
		if domain, tenantRedirects := parseNames(string(data)); domain != "" {
			o.Domain, o.Redirects = domain, tenantRedirects
		}
	}
	return o, nil
}

// FirstAddress is where a tenant of a multi-tenant install began, or "" for the site
// itself, which has none.
func (s *DomainsService) FirstAddress(tenantID string) string {
	o, err := s.owner(tenantID)
	if err != nil {
		return ""
	}
	return o.First
}

// namesFault is why a list of redirect domains cannot be the owner's, or "". A tenant's
// are names of its own: nothing under the install's domain, which is the site's and the
// other tenants'. Its first address, when it redirects, is there already and stays.
func (o domainsOwner) namesFault(names []string) string {
	if o.Tenant == "" {
		return RedirectNamesFault(o.Domain, config.EnableMultiTenant, names)
	}
	asked := make([]string, 0, len(names))
	for _, name := range names {
		if name == o.First && o.Domain != o.First {
			continue
		}
		asked = append(asked, name)
	}
	if fault := RedirectNamesFault(o.Domain, false, asked); fault != "" {
		return fault
	}
	for _, name := range asked {
		if name == o.Install || strings.HasSuffix(name, "."+o.Install) {
			return fmt.Sprintf("'%s' is under %s, which is the site's own: a tenant's redirect domain is a name of its own.", name, o.Install)
		}
	}
	return ""
}

// ownsJob says whether a job's request is about this owner.
func (o domainsOwner) ownsJob(id string) bool {
	request, err := readDomainsRequest(id)
	return err == nil && request.Tenant == o.Tenant
}

// DomainsLookup is what DNS says of one name, for the card the wizard shows while the
// name is set up. It decides nothing: root checks everything again in the job.
type DomainsLookup struct {
	Name  string `json:"name"`
	Fault string `json:"fault,omitempty"`
	// The address record of the name itself, the one that is needed.
	AddressesWanted []string `json:"addressesWanted"`
	AddressesFound  []string `json:"addressesFound"`
	PointsHere      bool     `json:"pointsHere"`
	// Reported and never held against the name: whether www.<name> and any other
	// subdomain (asked through a made-up one) point here too.
	WWW      bool `json:"www"`
	Wildcard bool `json:"wildcard"`
	// The certificate record of a name whose DNS this server does not manage:
	// _acme-challenge.<name> has to be a CNAME to RecordWanted. RecordWanted is empty
	// when the server has no challenge domain. Whether the name needs the record at all
	// is something only root knows (a check job says).
	RecordWanted string `json:"recordWanted"`
	RecordFound  string `json:"recordFound"`
	RecordOK     bool   `json:"recordOk"`
	// RecordError is set when no resolver could be asked: not the same as "no record".
	RecordError string `json:"recordError,omitempty"`
}

// DomainsJobRequest is the job file the Go server writes and t8k-domains.sh reads.
type DomainsJobRequest struct {
	Action   string   `json:"action"`
	Names    []string `json:"names"`
	QueuedAt string   `json:"queuedAt"`
	// Tenant is the tenant of a multi-tenant install the job is for; empty for a job
	// about the site itself. It is written from the signed-in admin's own tenant, never
	// from anything the request said.
	Tenant string `json:"tenant,omitempty"`
}

// domainsJobState is the state file t8k-domains.sh writes, whole, at each phase.
type domainsJobState struct {
	Status    string          `json:"status"`
	JobID     string          `json:"jobId,omitempty"`
	Phase     string          `json:"phase,omitempty"`
	Message   string          `json:"message,omitempty"`
	StartedAt string          `json:"startedAt,omitempty"`
	UpdatedAt string          `json:"updatedAt,omitempty"`
	Result    json.RawMessage `json:"result,omitempty"`
}

// DomainsJob is a job as the browser sees it.
type DomainsJob struct {
	JobID    string   `json:"jobId"`
	Action   string   `json:"action"`
	Names    []string `json:"names"`
	QueuedAt string   `json:"queuedAt"`
	// Status is queued (nothing has started it yet), started, succeeded or failed.
	Status string `json:"status"`
	// Waiting is true for a queued job while the concierge is at work: it is behind
	// another job, a build of a site for one.
	Waiting   bool            `json:"waiting"`
	Phase     string          `json:"phase,omitempty"`
	Message   string          `json:"message,omitempty"`
	StartedAt string          `json:"startedAt,omitempty"`
	Result    json.RawMessage `json:"result,omitempty"`
	LogTail   string          `json:"logTail,omitempty"`
}

// DomainsService serves /api/v1/domains*.
type DomainsService struct {
	logger *logging.ChanneledLogger
}

// NewDomainsService creates the domains service.
func NewDomainsService(logger *logging.ChanneledLogger) *DomainsService {
	return &DomainsService{logger: logger}
}

func (s *DomainsService) warn(msg string, args ...any) {
	if s.logger != nil {
		s.logger.System().Warn(msg, args...)
	}
}

// available is true where a job can be queued and run: a production install with the
// concierge's mailbox, which is where a rebuild is available too, and with a site.env
// that names the site's domain.
func (s *DomainsService) available() bool {
	if !PublishEnabled(config.BackendPath) {
		return false
	}
	domain, _ := readSiteNames()
	return domain != ""
}

// readSiteNames returns the site's domain and its redirect domains from site.env.
// SiteNames returns the install's domain and redirect domains as site.env records them,
// or "" when this is no production install.
func SiteNames() (string, []string) {
	return readSiteNames()
}

func readSiteNames() (string, []string) {
	data, err := os.ReadFile(SiteEnvPath(config.BackendPath))
	if err != nil {
		return "", nil
	}
	return parseNames(string(data))
}

// parseNames reads the two lines of names that site.env and a tenant's record share.
func parseNames(text string) (string, []string) {
	data := []byte(text)
	domain := ""
	var redirects []string
	for _, line := range strings.Split(string(data), "\n") {
		if value, ok := strings.CutPrefix(line, "T8K_DOMAIN="); ok && domain == "" {
			domain = strings.TrimSpace(value)
		}
		if value, ok := strings.CutPrefix(line, "T8K_REDIRECT_DOMAINS="); ok && redirects == nil {
			for _, name := range strings.Split(strings.TrimSpace(value), ",") {
				if ValidHostname(name) {
					redirects = append(redirects, name)
				}
			}
		}
	}
	if !ValidHostname(domain) {
		return "", nil
	}
	return domain, redirects
}

// serverChallengeDomain returns this server's challenge domain, or "".
func serverChallengeDomain() string {
	data, err := os.ReadFile(ServerEnvFile)
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(string(data), "\n") {
		if value, ok := strings.CutPrefix(line, "T8K_CHALLENGE_DOMAIN="); ok {
			if value = strings.TrimSpace(value); ValidHostname(value) {
				return value
			}
		}
	}
	return ""
}

// readSiteCertificate returns the names and the last day of the certificate the site
// serves, or nil when it cannot be read.
func readSiteCertificate() *DomainsCertificate {
	return readCertificate(SiteCertificatePath(config.BackendPath))
}

func readCertificate(path string) *DomainsCertificate {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	block, _ := pem.Decode(data)
	if block == nil {
		return nil
	}
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		return nil
	}
	names := cert.DNSNames
	if names == nil {
		names = []string{}
	}
	return &DomainsCertificate{Names: names, NotAfter: cert.NotAfter.UTC().Format(time.RFC3339)}
}

func sortedUnique(values []string) []string {
	seen := map[string]bool{}
	out := []string{}
	for _, v := range values {
		if !seen[v] {
			seen[v] = true
			out = append(out, v)
		}
	}
	sort.Strings(out)
	return out
}

// pointsAt reports whether found is something, and nothing but addresses of wanted.
func pointsAt(found, wanted []string) bool {
	if len(found) == 0 {
		return false
	}
	have := map[string]bool{}
	for _, w := range wanted {
		have[w] = true
	}
	for _, f := range found {
		if !have[f] {
			return false
		}
	}
	return true
}

// fetchRedirect asks https://<name>/t8k-check, following no redirect, and returns the
// status and where it sends the visitor. Tests replace it.
var fetchRedirect = func(ctx context.Context, name string) (int, string, error) {
	client := &http.Client{
		Timeout:       domainsLookupLimit,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://"+name+"/t8k-check", nil)
	if err != nil {
		return 0, "", err
	}
	resp, err := client.Do(req)
	if err != nil {
		return 0, "", err
	}
	defer resp.Body.Close()
	return resp.StatusCode, resp.Header.Get("Location"), nil
}

// State returns the site's names and how they stand.
func (s *DomainsService) State() (*DomainsState, error) {
	return s.StateFor("")
}

// StateFor is State for the signed-in admin's tenant: the site's names for "default",
// and on a multi-tenant install one tenant's own names for any other.
func (s *DomainsService) StateFor(tenantID string) (*DomainsState, error) {
	if !s.available() {
		return nil, ErrDomainsUnavailable
	}
	o, err := s.owner(tenantID)
	if err != nil {
		return nil, err
	}
	domain, redirects := o.Domain, o.Redirects
	ctx, cancel := context.WithTimeout(context.Background(), domainsLookupLimit)
	defer cancel()

	state := &DomainsState{
		Domain:          domain,
		RedirectDomains: make([]DomainsRedirect, len(redirects)),
		MultiTenant:     config.EnableMultiTenant,
		ChallengeDomain: serverChallengeDomain(),
		// Where a name has to point: the install's own addresses, for a tenant too.
		Addresses:   lookupAddresses(ctx, o.Install),
		Certificate: readSiteCertificate(),
		SaasNode:    config.ProvisioningSecret != "",
	}
	// The domain the customer named when they ordered: offered until it is the domain.
	if wanted := readWantedDomain(o.noteTenant()); wanted != "" {
		switch {
		case wanted == domain:
			if err := forgetWantedDomain(o.noteTenant()); err != nil {
				s.warn("domains: the wanted domain's note could not be removed", "error", err.Error())
			}
		case slices.Contains(redirects, wanted):
			state.WantedDomain, state.WantedState = wanted, WantedAdded
		default:
			state.WantedDomain, state.WantedState = wanted, WantedAsked
		}
	}
	if o.Tenant != "" {
		// A tenant has no tenants under it, and is not what a hub names.
		state.MultiTenant = false
		state.SaasNode = false
		state.Tenant = o.Tenant
		state.FirstAddress = o.First
		state.Certificate = readCertificate(TenantCertificatePath(config.BackendPath, o.Tenant))
	}

	var wg sync.WaitGroup
	for i, name := range redirects {
		wg.Add(1)
		go func(i int, name string) {
			defer wg.Done()
			redirect := DomainsRedirect{Name: name, PointsHere: pointsAt(lookupAddresses(ctx, name), state.Addresses)}
			status, location, err := fetchRedirect(ctx, name)
			switch {
			case err != nil:
				redirect.Answers = "unreachable"
			case status == http.StatusMovedPermanently && location == "https://"+domain+"/t8k-check":
				redirect.Answers = "yes"
			default:
				redirect.Answers = "no"
				redirect.Detail = fmt.Sprintf("HTTP %d", status)
				if location != "" {
					redirect.Detail += " to " + location
				}
			}
			state.RedirectDomains[i] = redirect
		}(i, name)
	}
	wg.Wait()

	domainsMu.Lock()
	// A job of another tenant, or of the site, is in the way but is not this owner's to
	// watch: it is not named.
	if busy := s.settle(); busy != "" && o.ownsJob(busy) {
		state.Job = busy
	}
	domainsMu.Unlock()
	return state, nil
}

func randomLabel() string {
	var b [6]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "t8k-probe-0"
	}
	return "t8k-probe-" + hex.EncodeToString(b[:])
}

// Lookup looks DNS up for the names the main admin is setting up, at once.
func (s *DomainsService) Lookup(names []string) ([]DomainsLookup, error) {
	return s.LookupFor("", names)
}

// LookupFor is Lookup for the signed-in admin's tenant.
func (s *DomainsService) LookupFor(tenantID string, names []string) ([]DomainsLookup, error) {
	if !s.available() {
		return nil, ErrDomainsUnavailable
	}
	if len(names) == 0 || len(names) > domainsMaxNames {
		return nil, &ErrDomainsInvalid{Message: fmt.Sprintf("Name between 1 and %d domains.", domainsMaxNames)}
	}
	o, err := s.owner(tenantID)
	if err != nil {
		return nil, err
	}
	redirects := o.Redirects
	ctx, cancel := context.WithTimeout(context.Background(), domainsLookupLimit)
	defer cancel()
	wanted := lookupAddresses(ctx, o.Install)
	challenge := serverChallengeDomain()
	have := map[string]bool{}
	for _, r := range redirects {
		have[r] = true
	}

	out := make([]DomainsLookup, len(names))
	var wg sync.WaitGroup
	for i, name := range names {
		out[i] = DomainsLookup{Name: name, AddressesWanted: wanted, AddressesFound: []string{}}
		// A name the site already has breaks no rule by being looked up again.
		if !have[name] {
			out[i].Fault = o.namesFault([]string{name})
		}
		if !ValidHostname(name) {
			continue
		}
		wg.Add(1)
		go func(l *DomainsLookup) {
			defer wg.Done()
			var inner sync.WaitGroup
			inner.Add(3)
			go func() {
				defer inner.Done()
				l.AddressesFound = lookupAddresses(ctx, l.Name)
				l.PointsHere = pointsAt(l.AddressesFound, wanted)
			}()
			go func() {
				defer inner.Done()
				l.WWW = pointsAt(lookupAddresses(ctx, "www."+l.Name), wanted)
			}()
			go func() {
				defer inner.Done()
				l.Wildcard = pointsAt(lookupAddresses(ctx, randomLabel()+"."+l.Name), wanted)
			}()
			if challenge != "" {
				l.RecordWanted = "_acme-challenge." + challenge
				found, err := lookupCNAMERecord(ctx, "_acme-challenge."+l.Name)
				if err != nil {
					l.RecordError = "No DNS resolver could be reached to read the record."
				} else {
					l.RecordFound = found
					l.RecordOK = found == l.RecordWanted
				}
			}
			inner.Wait()
		}(&out[i])
	}
	wg.Wait()
	return out, nil
}

func domainsRequestPath(jobID string) string {
	return filepath.Join(DomainJobsDir(config.BackendPath), jobID+".json")
}

func domainsStatePath(jobID string) string {
	return filepath.Join(DomainJobsDir(config.BackendPath), jobID+".state.json")
}

func domainsLogPath(jobID string) string {
	return filepath.Join(DomainJobsDir(config.BackendPath), jobID+".log")
}

func domainsTriggerPath(jobID string) string {
	return filepath.Join(StateDir(), "build-"+jobID+".csv")
}

func readDomainsRequest(jobID string) (*DomainsJobRequest, error) {
	data, err := os.ReadFile(domainsRequestPath(jobID))
	if err != nil {
		return nil, err
	}
	var request DomainsJobRequest
	if err := json.Unmarshal(data, &request); err != nil {
		return nil, err
	}
	return &request, nil
}

// readDomainsState returns the job's state, or nil when the script has written none.
func readDomainsState(jobID string) *domainsJobState {
	data, err := os.ReadFile(domainsStatePath(jobID))
	if err != nil {
		return nil
	}
	var state domainsJobState
	if err := json.Unmarshal(data, &state); err != nil {
		return nil
	}
	return &state
}

func domainsJobEnded(state *domainsJobState) bool {
	return state != nil && (state.Status == domainsStatusSucceeded || state.Status == domainsStatusFailed)
}

// domainsJobIDs lists the ids of the jobs in the folder, newest first.
func domainsJobIDs() []string {
	entries, _ := os.ReadDir(DomainJobsDir(config.BackendPath))
	type job struct {
		id   string
		when time.Time
	}
	var jobs []job
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasSuffix(name, ".json") || strings.HasSuffix(name, ".state.json") {
			continue
		}
		id := strings.TrimSuffix(name, ".json")
		if !domainsJobIDFormat.MatchString(id) {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		jobs = append(jobs, job{id: id, when: info.ModTime()})
	}
	sort.Slice(jobs, func(i, j int) bool {
		if jobs[i].when.Equal(jobs[j].when) {
			return jobs[i].id > jobs[j].id
		}
		return jobs[i].when.After(jobs[j].when)
	})
	ids := make([]string, len(jobs))
	for i, j := range jobs {
		ids[i] = j.id
	}
	return ids
}

// settle brings this install's domains jobs to rest and returns the id of the one still
// queued or running, if any. The caller holds domainsMu. A job that can no longer finish
// is marked failed by the rule the rebuild's jobs follow (jobAlive): the concierge's
// heartbeat is stale, and the job was not queued within the last half minute.
func (s *DomainsService) settle() string {
	now := rebuildNow()
	busy := ""
	for _, id := range domainsJobIDs() {
		state := readDomainsState(id)
		if domainsJobEnded(state) {
			continue
		}
		request, err := readDomainsRequest(id)
		if err != nil {
			continue
		}
		alive := heartbeatFresh(now)
		if !alive && state == nil {
			queuedAt, err := parseJobTime(request.QueuedAt)
			alive = err == nil && now.Sub(queuedAt) < rebuildLiveWindow
		}
		if alive {
			if busy == "" {
				busy = id
			}
			continue
		}
		message := rebuildInterruptedMsg
		if state == nil {
			if _, err := os.Stat(domainsTriggerPath(id)); err == nil {
				// Nothing picked the trigger up; it must not start a job already reported
				// as failed.
				_ = os.Remove(domainsTriggerPath(id))
				message = rebuildNotPickedUpMsg
			} else {
				message = rebuildTriggerLostMsg
			}
		}
		failed, _ := json.Marshal(domainsJobState{Status: domainsStatusFailed, JobID: id, Message: message})
		if err := utilities.WriteFileAtomic(domainsStatePath(id), failed, 0o644); err != nil {
			s.warn("domains: cannot mark job failed", "jobId", id, "error", err.Error())
			continue
		}
		s.warn("domains: job marked failed", "jobId", id, "reason", message)
	}
	return busy
}

// prune keeps the newest jobs and deletes the files of older ones that have ended.
func (s *DomainsService) prune() {
	for i, id := range domainsJobIDs() {
		if i < domainsJobsKept || !domainsJobEnded(readDomainsState(id)) {
			continue
		}
		_ = os.Remove(domainsRequestPath(id))
		_ = os.Remove(domainsStatePath(id))
		_ = os.Remove(domainsLogPath(id))
	}
}

// Queue writes a job's request and its trigger, and returns the job's id. One job at a
// time: while one is queued or running the request is refused with that job's id.
func (s *DomainsService) Queue(action string, names []string) (string, error) {
	return s.QueueFor("", action, names)
}

// QueueFor is Queue for the signed-in admin's tenant, which is written into the job's
// request: t8k-domains.sh reads it there and acts on that tenant alone.
func (s *DomainsService) QueueFor(tenantID, action string, names []string) (string, error) {
	if !s.available() {
		return "", ErrDomainsUnavailable
	}
	o, err := s.owner(tenantID)
	if err != nil {
		return "", err
	}
	target, ok := PublishTargetFromBackend(config.BackendPath)
	if !ok {
		return "", ErrDomainsUnavailable
	}
	if names == nil {
		names = []string{}
	}
	if len(names) > domainsMaxNames {
		return "", &ErrDomainsInvalid{Message: fmt.Sprintf("Name at most %d domains.", domainsMaxNames)}
	}
	redirects := o.Redirects
	switch action {
	case DomainsActionPromote:
		if len(names) != 1 {
			return "", &ErrDomainsInvalid{Message: "Name the one redirect domain to make the site's domain."}
		}
		if !ValidHostname(names[0]) || !slices.Contains(redirects, names[0]) {
			return "", &ErrDomainsInvalid{Message: fmt.Sprintf("'%s' is not one of your redirect domains. Add it as one first.", names[0])}
		}
	case DomainsActionCheck:
		if len(names) == 0 {
			return "", &ErrDomainsInvalid{Message: "Name the domains to check."}
		}
		for _, name := range names {
			if !ValidHostname(name) {
				return "", &ErrDomainsInvalid{Message: fmt.Sprintf("'%s' is not a hostname: lowercase letters, digits, '-' and '.' only.", name)}
			}
		}
	case DomainsActionSet:
		if fault := o.namesFault(names); fault != "" {
			return "", &ErrDomainsInvalid{Message: fault}
		}
	default:
		return "", &ErrDomainsInvalid{Message: "Unknown action."}
	}

	domainsMu.Lock()
	defer domainsMu.Unlock()

	if busy := s.settle(); busy != "" {
		// One job at a time for the whole install. A job that is not this owner's is
		// in the way without being named.
		if !o.ownsJob(busy) {
			busy = ""
		}
		return "", &ErrDomainsBusy{JobID: busy}
	}
	dir := DomainJobsDir(config.BackendPath)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", fmt.Errorf("mkdir domain-jobs: %w", err)
	}
	jobID := security.GenerateULID()
	request, err := json.Marshal(DomainsJobRequest{
		Action:   action,
		Names:    names,
		QueuedAt: rebuildNow().UTC().Format(time.RFC3339),
		Tenant:   o.Tenant,
	})
	if err != nil {
		return "", err
	}
	// The request is written before the trigger: the script reads it when it starts.
	if err := utilities.WriteFileAtomic(domainsRequestPath(jobID), request, 0o644); err != nil {
		return "", err
	}
	line := fmt.Sprintf("site=%s,command=domains,job=%s\n", target.Site, jobID)
	if err := os.WriteFile(domainsTriggerPath(jobID), []byte(line), 0o644); err != nil {
		_ = os.Remove(domainsRequestPath(jobID))
		return "", fmt.Errorf("write trigger: %w", err)
	}
	s.prune()
	return jobID, nil
}

// Job returns a job with its state and the tail of its log.
func (s *DomainsService) Job(jobID string) (*DomainsJob, error) {
	return s.JobFor("", jobID)
}

// JobFor is Job for the signed-in admin's tenant: a job of another tenant, or of the
// site, is not found.
func (s *DomainsService) JobFor(tenantID, jobID string) (*DomainsJob, error) {
	if !s.available() {
		return nil, ErrDomainsUnavailable
	}
	o, err := s.owner(tenantID)
	if err != nil {
		return nil, err
	}
	if !domainsJobIDFormat.MatchString(jobID) {
		return nil, ErrDomainsNotFound
	}

	domainsMu.Lock()
	defer domainsMu.Unlock()
	s.settle()

	request, err := readDomainsRequest(jobID)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, ErrDomainsNotFound
		}
		return nil, err
	}
	if request.Tenant != o.Tenant {
		return nil, ErrDomainsNotFound
	}
	names := request.Names
	if names == nil {
		names = []string{}
	}
	job := &DomainsJob{JobID: jobID, Action: request.Action, Names: names, QueuedAt: request.QueuedAt, Status: domainsStatusQueued}
	if state := readDomainsState(jobID); state != nil {
		job.Status = state.Status
		job.Phase = state.Phase
		job.Message = state.Message
		job.StartedAt = state.StartedAt
		job.Result = state.Result
	} else {
		job.Waiting = heartbeatFresh(rebuildNow())
	}
	if tail, err := tailFileLines(domainsLogPath(jobID), rebuildLogTailLines); err == nil {
		job.LogTail = tail
	}
	return job, nil
}
