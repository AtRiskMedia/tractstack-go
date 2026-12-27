package webfetch

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
	"time"
)

func TestPublicAddress(t *testing.T) {
	for _, address := range []string{
		"127.0.0.1", "10.1.2.3", "172.16.0.1", "192.168.1.1", "169.254.169.254", "100.64.0.1", "0.0.0.0", "0.1.2.3",
		"224.0.0.1", "255.255.255.255", "198.18.0.1", "::1", "::", "fe80::1", "fc00::1", "fd12::1", "ff02::1",
		"::ffff:127.0.0.1", "::ffff:10.0.0.1", "::7f00:1", "64:ff9b::7f00:1", "2002:7f00:1::", "2001:db8::1", "fe80::1%eth0",
	} {
		if PublicAddress(netip.MustParseAddr(address)) {
			t.Errorf("%s is taken for a public address", address)
		}
	}
	for _, address := range []string{"1.1.1.1", "142.250.80.46", "2606:4700:4700::1111", "::ffff:1.1.1.1"} {
		if !PublicAddress(netip.MustParseAddr(address)) {
			t.Errorf("%s is refused", address)
		}
	}
}

func TestGetRefuses(t *testing.T) {
	local := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("inside")) }))
	defer local.Close()
	open := New(5 * time.Second)
	open.AllowHTTP = true
	named := New(5*time.Second, "cdn.example")
	for address, client := range map[string]*Client{
		"http://1.1.1.1/":          New(time.Second),
		"file:///etc/passwd":       open,
		"https://u:p@example.org/": open,
		"https://example.org:22/":  open,
		"https:///x":               open,
		"https://other.example/":   named,
		"http://127.0.0.1/":        open,
		"http://localhost/":        open,
		"http://[::1]/":            open,
		"http://2130706433/":       open,
	} {
		if page, err := client.Get(t.Context(), address, 100); err == nil {
			t.Errorf("%s answered %q", address, page.Body)
		}
	}
}

func TestGet(t *testing.T) {
	var agent string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		agent = r.UserAgent()
		switch r.URL.Path {
		case "/moved":
			http.Redirect(w, r, "/page", http.StatusFound)
		case "/round":
			http.Redirect(w, r, "/round", http.StatusFound)
		case "/away":
			http.Redirect(w, r, "file:///etc/passwd", http.StatusFound)
		case "/gone":
			w.WriteHeader(http.StatusGone)
		default:
			_, _ = w.Write([]byte(strings.Repeat("x", 100)))
		}
	}))
	defer server.Close()
	client := New(5 * time.Second).ForTest(nil)
	client.AllowHTTP = true
	get := func(path string, most int64) (*Page, error) {
		return client.Get(context.Background(), server.URL+path, most)
	}
	if page, err := get("/moved", 100); err != nil || len(page.Body) != 100 || page.URL.Path != "/page" {
		t.Errorf("moved: %+v, %v", page, err)
	}
	if _, err := get("/page", 99); !errors.Is(err, ErrTooLarge) {
		t.Errorf("too large: %v", err)
	}
	var status *StatusError
	if _, err := get("/gone", 100); !errors.As(err, &status) || status.Status != http.StatusGone {
		t.Errorf("gone: %v", err)
	}
	for _, path := range []string{"/round", "/away"} {
		if _, err := get(path, 100); !errors.Is(err, ErrRefused) {
			t.Errorf("%s: %v", path, err)
		}
	}
	if agent != UserAgent {
		t.Errorf("agent %q", agent)
	}
}
