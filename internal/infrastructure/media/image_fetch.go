package media

import (
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
	"syscall"
	"time"
)

// ErrImageURLRefused wraps every image URL, redirect or address the fetch refuses.
var ErrImageURLRefused = errors.New("refused image URL")

const (
	imageFetchTimeout      = 30 * time.Second
	imageFetchMaxRedirects = 3
)

// imageFetchAddressAllowed reports whether the fetch may connect to ip. It runs after
// DNS resolution, at dial time, so a name that resolves (or re-resolves) to a private
// address is refused. Tests replace it to reach httptest servers on 127.0.0.1.
var imageFetchAddressAllowed = func(ip net.IP) bool {
	return !(ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() ||
		ip.IsInterfaceLocalMulticast() || ip.IsMulticast() || ip.IsUnspecified())
}

// imageFetchTLSConfig is the fetch's TLS configuration; nil means Go's defaults. Tests
// set it to trust an httptest server's certificate.
var imageFetchTLSConfig *tls.Config

// ImageURLHost is the host of rawURL, for logging a refused URL; "" if it does not parse.
func ImageURLHost(rawURL string) string {
	parsed, err := url.Parse(rawURL)
	if err != nil {
		return ""
	}
	return parsed.Hostname()
}

// checkImageURL allows only https URLs, without credentials, on an allowed host.
func checkImageURL(target *url.URL, allowedHosts []string) error {
	if target.Scheme != "https" {
		return fmt.Errorf("%w: scheme %q", ErrImageURLRefused, target.Scheme)
	}
	if target.User != nil {
		return fmt.Errorf("%w: credentials in URL", ErrImageURLRefused)
	}
	host := strings.ToLower(target.Hostname())
	for _, allowed := range allowedHosts {
		if allowed != "" && host == strings.ToLower(allowed) {
			return nil
		}
	}
	return fmt.Errorf("%w: host %q not allowed", ErrImageURLRefused, host)
}

func newImageFetchClient(allowedHosts []string) *http.Client {
	dialer := &net.Dialer{
		Timeout: 10 * time.Second,
		Control: func(_, address string, _ syscall.RawConn) error {
			host, _, err := net.SplitHostPort(address)
			if err != nil {
				return fmt.Errorf("%w: address %q", ErrImageURLRefused, address)
			}
			ip := net.ParseIP(host)
			if ip == nil || !imageFetchAddressAllowed(ip) {
				return fmt.Errorf("%w: address %s", ErrImageURLRefused, host)
			}
			return nil
		},
	}
	return &http.Client{
		Timeout: imageFetchTimeout,
		Transport: &http.Transport{
			Proxy:               nil,
			DialContext:         dialer.DialContext,
			TLSClientConfig:     imageFetchTLSConfig,
			TLSHandshakeTimeout: 10 * time.Second,
		},
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) > imageFetchMaxRedirects {
				return fmt.Errorf("%w: more than %d redirects", ErrImageURLRefused, imageFetchMaxRedirects)
			}
			return checkImageURL(req.URL, allowedHosts)
		},
	}
}

// fetchImage downloads rawURL, at most MaxImageBytes, from an allowed host.
func fetchImage(rawURL string, allowedHosts []string) ([]byte, error) {
	target, err := url.Parse(rawURL)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrImageURLRefused, err)
	}
	if err := checkImageURL(target, allowedHosts); err != nil {
		return nil, err
	}
	resp, err := newImageFetchClient(allowedHosts).Get(target.String())
	if err != nil {
		return nil, fmt.Errorf("failed to download image: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("download failed with status: %d", resp.StatusCode)
	}
	return readAllLimited(resp.Body, MaxImageBytes)
}
