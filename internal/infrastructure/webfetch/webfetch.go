// Package webfetch reads addresses on the open web that a person or another site named. It
// connects only to public addresses, checked after the name is resolved and at every
// redirect, so it cannot be used to reach the server itself or its network.
package webfetch

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strings"
	"syscall"
	"time"
)

var (
	// ErrRefused marks an address the client will not read.
	ErrRefused = errors.New("refused address")
	// ErrTooLarge marks an answer larger than the caller allows.
	ErrTooLarge = errors.New("the answer is too large")
)

// StatusError is an answer that is not 200.
type StatusError struct {
	Status int
	// RetryAfter is the header of that name, as sent.
	RetryAfter string
}

func (e *StatusError) Error() string { return fmt.Sprintf("answered %d", e.Status) }

const maxRedirects = 5

// UserAgent names the client without naming the site or person it reads for.
const UserAgent = "TractStack/1.0 (+https://tractstack.org)"

// refusedPrefixes are the ranges netip has no test for: shared, reserved, documentation and
// benchmark addresses, and the IPv6 forms that wrap an IPv4 address.
var refusedPrefixes = func() []netip.Prefix {
	var prefixes []netip.Prefix
	for _, prefix := range []string{
		"0.0.0.0/8", "100.64.0.0/10", "192.0.0.0/24", "192.0.2.0/24", "192.88.99.0/24", "198.18.0.0/15",
		"198.51.100.0/24", "203.0.113.0/24", "240.0.0.0/4",
		"::/96", "64:ff9b::/96", "64:ff9b:1::/48", "100::/64", "2001::/23", "2001:db8::/32", "2002::/16", "fec0::/10",
	} {
		prefixes = append(prefixes, netip.MustParsePrefix(prefix))
	}
	return prefixes
}()

// PublicAddress reports whether an address is on the open internet.
func PublicAddress(addr netip.Addr) bool {
	addr = addr.Unmap().WithZone("")
	if !addr.IsGlobalUnicast() || addr.IsPrivate() {
		return false
	}
	return !slices.ContainsFunc(refusedPrefixes, func(p netip.Prefix) bool { return p.Contains(addr) }) && !ownAddress(addr)
}

// ownAddress reports whether an address is one of this machine's: a public one leads to the
// other sites it serves.
func ownAddress(addr netip.Addr) bool {
	own, err := net.InterfaceAddrs()
	if err != nil {
		return true
	}
	for _, entry := range own {
		if prefix, err := netip.ParsePrefix(entry.String()); err == nil && prefix.Addr().Unmap() == addr {
			return true
		}
	}
	return false
}

// Client reads from the open web.
type Client struct {
	// Hosts, when set, are the only hosts read.
	Hosts []string
	// AllowHTTP reads http addresses too. Only https is read without it.
	AllowHTTP bool

	http *http.Client
	// Tests replace these two to reach a server on 127.0.0.1.
	allowed func(netip.Addr) bool
	ports   []string
}

// New makes a client that gives up after timeout.
func New(timeout time.Duration, hosts ...string) *Client {
	c := &Client{Hosts: hosts, allowed: PublicAddress, ports: []string{"", "80", "443"}}
	dialer := &net.Dialer{Timeout: 10 * time.Second, Control: func(_, address string, _ syscall.RawConn) error {
		target, err := netip.ParseAddrPort(address)
		if err != nil || !c.allowed(target.Addr()) {
			return fmt.Errorf("%w: %s", ErrRefused, address)
		}
		return nil
	}}
	c.http = &http.Client{
		Timeout: timeout,
		Transport: &http.Transport{
			Proxy: nil, DialContext: dialer.DialContext, TLSHandshakeTimeout: 10 * time.Second,
			ForceAttemptHTTP2: true, MaxIdleConnsPerHost: 4, IdleConnTimeout: 30 * time.Second,
			MaxResponseHeaderBytes: 64 << 10,
		},
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) > maxRedirects {
				return fmt.Errorf("%w: too many redirects", ErrRefused)
			}
			return c.check(req.URL)
		},
	}
	return c
}

// ForTest lets a client reach a test server on this machine, trusting its certificate.
func (c *Client) ForTest(trust *tls.Config) *Client {
	c.allowed, c.ports = func(netip.Addr) bool { return true }, nil
	c.http.Transport.(*http.Transport).TLSClientConfig = trust
	return c
}

// Resolve lets a test server stand for any host: address gives where to connect.
func (c *Client) Resolve(address func(host string) string) {
	dialer := &net.Dialer{Timeout: 5 * time.Second}
	c.http.Transport.(*http.Transport).DialContext = func(ctx context.Context, network, target string) (net.Conn, error) {
		return dialer.DialContext(ctx, network, address(target))
	}
}

func (c *Client) check(target *url.URL) error {
	host := strings.ToLower(target.Hostname())
	switch {
	case target.Scheme != "https" && !(c.AllowHTTP && target.Scheme == "http"):
		return fmt.Errorf("%w: scheme %q", ErrRefused, target.Scheme)
	case target.User != nil:
		return fmt.Errorf("%w: a name or password in the address", ErrRefused)
	case host == "":
		return fmt.Errorf("%w: no host", ErrRefused)
	case c.ports != nil && !slices.Contains(c.ports, target.Port()):
		return fmt.Errorf("%w: port %s", ErrRefused, target.Port())
	case len(c.Hosts) > 0 && !slices.Contains(c.Hosts, host):
		return fmt.Errorf("%w: host %q", ErrRefused, host)
	}
	return nil
}

// Page is what an address answered.
type Page struct {
	// URL is where the answer came from, after redirects.
	URL    *url.URL
	Header http.Header
	Body   []byte
}

// Get reads an address, at most maxBytes of it. An answer that is not 200 is a StatusError.
func (c *Client) Get(ctx context.Context, address string, maxBytes int64) (*Page, error) {
	target, err := url.Parse(address)
	if err != nil {
		return nil, fmt.Errorf("%w: not an address", ErrRefused)
	}
	if err := c.check(target); err != nil {
		return nil, err
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, target.String(), nil)
	if err != nil {
		return nil, fmt.Errorf("%w: not an address", ErrRefused)
	}
	request.Header.Set("User-Agent", UserAgent)
	response, err := c.http.Do(request)
	if err != nil {
		return nil, err
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode != http.StatusOK {
		return nil, &StatusError{Status: response.StatusCode, RetryAfter: response.Header.Get("Retry-After")}
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, maxBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(body)) > maxBytes {
		return nil, ErrTooLarge
	}
	return &Page{URL: response.Request.URL, Header: response.Header, Body: body}, nil
}
