package media

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
)

// fetchTestServer is an https server on 127.0.0.1 that the fetch trusts. With
// allowLoopback the dial-time address check is replaced so the fetch can reach it.
func fetchTestServer(t *testing.T, allowLoopback bool, handler http.Handler) (*httptest.Server, *int32) {
	t.Helper()
	var hits int32
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&hits, 1)
		handler.ServeHTTP(w, r)
	}))
	t.Cleanup(server.Close)

	pool := x509.NewCertPool()
	pool.AddCert(server.Certificate())
	previousTLS, previousCheck := imageFetchTLSConfig, imageFetchAddressAllowed
	imageFetchTLSConfig = &tls.Config{RootCAs: pool}
	if allowLoopback {
		imageFetchAddressAllowed = func(net.IP) bool { return true }
	}
	t.Cleanup(func() { imageFetchTLSConfig, imageFetchAddressAllowed = previousTLS, previousCheck })
	return server, &hits
}

func servePNG(t *testing.T) http.HandlerFunc {
	raw := encodePNG(t, 4, 4)
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(raw)
	}
}

func TestProcessURLRefusesLoopback(t *testing.T) {
	server, hits := fetchTestServer(t, false, servePNG(t))
	processor := NewImageProcessor(t.TempDir())
	_, _, err := processor.ProcessURL(server.URL+"/a.png", "01JFILE", []string{"127.0.0.1"})
	if !errors.Is(err, ErrImageURLRefused) {
		t.Fatalf("err = %v, want ErrImageURLRefused", err)
	}
	if atomic.LoadInt32(hits) != 0 {
		t.Error("the loopback server was reached")
	}
	for _, ip := range []string{"127.0.0.1", "::1", "10.0.0.1", "192.168.1.1", "172.16.0.1", "169.254.169.254", "0.0.0.0", "224.0.0.1", "fe80::1", "::ffff:127.0.0.1"} {
		if imageFetchAddressAllowed(net.ParseIP(ip)) {
			t.Errorf("%s allowed", ip)
		}
	}
	if !imageFetchAddressAllowed(net.ParseIP("23.227.38.65")) {
		t.Error("a public address refused")
	}
}

func TestProcessURLRefusesHostOutsideAllowlist(t *testing.T) {
	server, hits := fetchTestServer(t, true, servePNG(t))
	mux := http.NewServeMux()
	redirector, _ := fetchTestServer(t, true, mux)
	mux.HandleFunc("/away", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "https://evil.example/x.png", http.StatusFound)
	})
	mux.HandleFunc("/plain", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, strings.Replace(server.URL, "https://", "http://", 1)+"/a.png", http.StatusFound)
	})
	processor := NewImageProcessor(t.TempDir())

	for _, target := range []string{
		server.URL + "/a.png", // host not on the list
		strings.Replace(server.URL, "https://", "http://", 1) + "/a.png", // not https
		"https://user:pass@127.0.0.1/a.png",                              // credentials
		"file:///etc/passwd",
		redirector.URL + "/away",  // redirect off the list
		redirector.URL + "/plain", // redirect to http
	} {
		allowed := []string{"cdn.shopify.com"}
		if strings.HasPrefix(target, redirector.URL) || strings.Contains(target, "user:pass") {
			allowed = []string{"127.0.0.1"}
		}
		if _, _, err := processor.ProcessURL(target, "01JFILE", allowed); !errors.Is(err, ErrImageURLRefused) {
			t.Errorf("%s: err = %v, want ErrImageURLRefused", target, err)
		}
	}
	if atomic.LoadInt32(hits) != 0 {
		t.Error("a refused URL reached the image server")
	}
	if host := ImageURLHost("https://cdn.shopify.com/s/files/a.png"); host != "cdn.shopify.com" {
		t.Errorf("ImageURLHost = %q", host)
	}
}

// At most three redirects, each on an allowed host; a fourth is refused.
func TestProcessURLRedirectCap(t *testing.T) {
	png := servePNG(t)
	mux := http.NewServeMux()
	mux.HandleFunc("/r/", func(w http.ResponseWriter, r *http.Request) {
		n, _ := strconv.Atoi(strings.TrimPrefix(r.URL.Path, "/r/"))
		if n == 0 {
			png(w, r)
			return
		}
		http.Redirect(w, r, fmt.Sprintf("/r/%d", n-1), http.StatusFound)
	})
	server, _ := fetchTestServer(t, true, mux)
	media := t.TempDir()
	processor := NewImageProcessor(media)

	src, srcSet, err := processor.ProcessURL(server.URL+"/r/3", "01JTHREE", []string{"127.0.0.1"})
	if err != nil || src != "/media/images/resources/01JTHREE_1920px.webp" || srcSet == nil {
		t.Fatalf("3 redirects: src %q, err %v", src, err)
	}
	if _, err := os.Stat(filepath.Join(media, "images", "resources", "01JTHREE_600px.webp")); err != nil {
		t.Errorf("responsive image not written: %v", err)
	}
	if _, _, err := processor.ProcessURL(server.URL+"/r/4", "01JFOUR", []string{"127.0.0.1"}); !errors.Is(err, ErrImageURLRefused) {
		t.Errorf("4 redirects: err = %v, want ErrImageURLRefused", err)
	}
}

// A body over the cap fails as a whole; nothing truncated is kept.
func TestProcessURLSizeCap(t *testing.T) {
	big := make([]byte, MaxImageBytes+1)
	copy(big, encodePNG(t, 1, 1))
	server, _ := fetchTestServer(t, true, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(big)
	}))
	media := t.TempDir()
	processor := NewImageProcessor(media)
	if _, _, err := processor.ProcessURL(server.URL+"/big.png", "01JBIG", []string{"127.0.0.1"}); !errors.Is(err, ErrInvalidImage) {
		t.Fatalf("err = %v, want ErrInvalidImage", err)
	}
	if _, err := os.Stat(filepath.Join(media, "images")); !os.IsNotExist(err) {
		t.Errorf("an oversized download wrote files (err %v)", err)
	}
	// And a download whose bytes are not an image is refused the same way.
	html, _ := fetchTestServer(t, true, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write([]byte("<html><script>alert(1)</script></html>"))
	}))
	if _, _, err := processor.ProcessURL(html.URL+"/x.png", "01JHTML", []string{"127.0.0.1"}); !errors.Is(err, ErrInvalidImage) {
		t.Errorf("html body: err = %v, want ErrInvalidImage", err)
	}
}
