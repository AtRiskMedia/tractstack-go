package sitereader

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"golang.org/x/text/encoding/charmap"

	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/webfetch"
)

var words = strings.Repeat("We mend bicycles for people who ride them to work. ", 12)

func read(t *testing.T, handler http.HandlerFunc) (*Site, []string, error) {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	// A name with a dot, as every real address has.
	address := strings.Replace(server.URL, "127.0.0.1", "127.0.0.1.nip.test", 1)
	reader := New(webfetch.New(5 * time.Second).ForTest(nil))
	reader.wait = 0
	var asked []string
	reader.Progress = func(a string) { asked = append(asked, a[len(address):]) }
	reader.client.Resolve(func(string) string { return strings.TrimPrefix(server.URL, "http://") })
	site, err := reader.Read(t.Context(), address+"/")
	return site, asked, err
}

func html(body string) string {
	return `<html lang="en-CA"><head><title> The  Shop </title><meta name="description" content="Bikes."></head><body>` + body + `</body></html>`
}

func TestReadsASite(t *testing.T) {
	site, asked, err := read(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		switch r.URL.Path {
		case "/":
			fmt.Fprint(w, html(`<style>h1{font-family:"Oswald",sans-serif;color:#AA3300}</style>
				<header><img src="/logo.png" alt="Shop logo"><nav><a href="/cart">Cart</a><a href="/news/">News</a><a href="/about#top">About</a><a href="/old">Old</a><a href="/fr/">Français</a><a href="/secret">Secret</a><a href="/list.pdf">PDF</a></nav></header>
				<main><h1>Bikes</h1><p>`+words+`</p><img data-src="/shop.jpg" src="data:x" alt="The shop"><img src="/pixel.gif" width="1"><img src="/drawing.svg">
				<img srcset="/s.jpg 400w, /m.jpg 1700w, /l.jpg 4000w" src="/s.jpg"><script>alert("no")</script>
				<a href="mailto:hi@bikes.example">Write to us</a><a href="javascript:alert(1)">x</a><a href="https://shop.example/x">Buy</a></main>`))
		case "/about":
			fmt.Fprint(w, html(`<main><h2>Us</h2><p>Since 1998. `+words+`</p><img src="/shop.jpg"></main>`))
		case "/old":
			http.Redirect(w, r, "/about", http.StatusMovedPermanently)
		case "/news/":
			encoded, _ := charmap.ISO8859_1.NewEncoder().String(html(`<main><p>Été à Montréal. ` + words + `</p></main>`))
			w.Header().Set("Content-Type", "text/html; charset=iso-8859-1")
			fmt.Fprint(w, encoded)
		case "/robots.txt":
			fmt.Fprint(w, "User-agent: *\nDisallow: /secret\n")
		case "/sitemap.xml":
			fmt.Fprintf(w, `<sitemapindex xmlns="http://www.sitemaps.org/schemas/sitemap/0.9"><sitemap><loc>http://%s/page-sitemap.xml</loc></sitemap></sitemapindex>`, r.Host)
		case "/page-sitemap.xml":
			fmt.Fprintf(w, `<urlset><url><loc>http://%s/team</loc></url><url><loc>http://elsewhere.example/x</loc></url></urlset>`, r.Host)
		case "/team":
			fmt.Fprint(w, html(`<main><p>Ann and Bo. `+words+`</p></main>`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range asked {
		if strings.Contains("/cart /secret /fr /list.pdf", strings.TrimSuffix(path, "/")) && path != "/" {
			t.Errorf("asked for %s", path)
		}
	}
	if len(site.Pages) != 4 || !strings.Contains(site.Pages[1].Text, "Since 1998") || site.Pages[0].Title != "The Shop" || site.Pages[0].Description != "Bikes." || site.Language != "en-ca" {
		t.Errorf("%d pages, asked %v, language %s", len(site.Pages), asked, site.Language)
	}
	var all string
	for _, page := range site.Pages {
		all += page.Text
	}
	if !strings.Contains(all, "Été à Montréal") || strings.Contains(all, "alert") || !strings.Contains(site.Pages[0].Text, "⟦p2⟧") {
		t.Errorf("text:\n%.600s", all)
	}
	if len(site.Pictures) != 3 || site.Logo != "p1" || site.Pictures[1].Alt != "The shop" || site.Pictures[1].Near != "Bikes" || !strings.HasSuffix(site.Pictures[2].Address, "/m.jpg") {
		t.Errorf("pictures %+v, logo %s", site.Pictures, site.Logo)
	}
	if len(site.Links) != 2 || site.Links[0].Address != "mailto:hi@bikes.example" || site.Links[1].Label != "Buy" {
		t.Errorf("links %+v", site.Links)
	}
	if len(site.Fonts) != 1 || site.Fonts[0] != "Oswald" || len(site.Colours) != 1 {
		t.Errorf("look %v %v", site.Fonts, site.Colours)
	}
}

func TestSitesThatCannotBeRead(t *testing.T) {
	page := func(status int, body string) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/robots.txt" {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			w.Header().Set("Content-Type", "text/html")
			w.WriteHeader(status)
			fmt.Fprint(w, body)
		}
	}
	for why, test := range map[string]struct {
		handler http.HandlerFunc
		want    Problem
	}{
		"needs JavaScript": {page(200, html(`<div id="root"></div>`)), ProblemEmpty},
		"refuses":          {page(403, "no"), ProblemRefused},
		"is broken":        {page(500, "oh"), ProblemUnreachable},
		"robots say no": {func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/robots.txt" {
				fmt.Fprint(w, "User-agent: *\nDisallow: /")
				return
			}
			fmt.Fprint(w, html("<p>"+words+"</p>"))
		}, ProblemRefused},
	} {
		_, _, err := read(t, test.handler)
		var problem *Error
		if !errors.As(err, &problem) || problem.Problem != test.want {
			t.Errorf("a site that %s: %v, want %s", why, err, test.want)
		}
	}
	for _, typed := range []string{"", "bikes", "file:///etc/passwd", "https://a:b@c.example", "two words.com", "javascript:alert(1)"} {
		if got := NormaliseAddress(typed); got != "" {
			t.Errorf("%q became %q", typed, got)
		}
	}
	if got := NormaliseAddress(" Bikes.example/shop#x "); got != "https://Bikes.example/shop" {
		t.Errorf("typed address became %q", got)
	}
}

func TestABusySiteIsAskedOnceMore(t *testing.T) {
	asked := 0
	site, _, err := read(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if asked++; asked == 1 {
			w.Header().Set("Retry-After", "1")
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		fmt.Fprint(w, html("<p>"+words+"</p>"))
	})
	if err != nil || len(site.Pages) != 1 || asked != 2 {
		t.Errorf("asked %d times: %v", asked, err)
	}
}

// Broken and hostile markup never stops the server.
func FuzzPage(f *testing.F) {
	f.Add("<main><table><tr><td><img src=x><p>")
	f.Add(strings.Repeat("<div>", 5000))
	f.Fuzz(func(t *testing.T, body string) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, body) }))
		defer server.Close()
		client := webfetch.New(5 * time.Second).ForTest(nil)
		client.AllowHTTP = true
		if page, err := client.Get(t.Context(), server.URL, 1<<20); err == nil {
			newCollector(&Site{}).page(page)
		}
	})
}

func TestTheSitesOwnMenuAndLinks(t *testing.T) {
	jobs, posts := 0, ""
	for i := range 20 {
		posts += fmt.Sprintf(`<h3>Post %d</h3><a href="/2026/post-%d">Read more</a>`, i, i)
	}
	page := func(title, body string) string {
		return `<html lang="en"><title>` + title + `</title><body><nav><a href="/season">Season</a><a href="/about/jobs">Jobs</a></nav><main><h1>` + title + `</h1><p>` + strings.Repeat("Some words about it that are worth reading. ", 8) + `</p>` + body + `</main>`
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		switch {
		case r.URL.Path == "/":
			_, _ = fmt.Fprint(w, page("Home", posts))
		case r.URL.Path == "/about/jobs":
			jobs++
			_, _ = fmt.Fprint(w, page("Jobs", ""))
		case r.URL.Path == "/season", strings.HasPrefix(r.URL.Path, "/2026/"):
			_, _ = fmt.Fprint(w, page("At "+r.URL.Path, `<a href="/2026/post-3?x=1#y">Third</a>`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	client := webfetch.New(5 * time.Second).ForTest(nil)
	client.Resolve(func(string) string { return strings.TrimPrefix(server.URL, "http://") })
	reader := New(client)
	reader.wait = 0
	site, err := reader.Read(t.Context(), "http://music.example/")
	if err != nil {
		t.Fatal(err)
	}
	if len(site.Pages) != MaxPages || !strings.HasSuffix(site.Pages[1].Address, "/season") || jobs != 0 {
		t.Errorf("%d pages, second %s, jobs read %d times", len(site.Pages), site.Pages[1].Address, jobs)
	}
	if !strings.Contains(site.Pages[0].Text, "Read more ⟦a1⟧") || site.Ways["a4"] != "http://music.example/2026/post-3" {
		t.Errorf("ways %v in %q", site.Ways, site.Pages[0].Text[:300])
	}
	more := reader.More(t.Context(), site, []string{"http://music.example/2026/post-19", "http://elsewhere.example/", "http://music.example/gone"})
	if len(more) != 1 || more[0].Title != "At /2026/post-19" || len(site.Pages) != MaxPages+1 || !strings.Contains(more[0].Text, "Third ⟦a4⟧") {
		t.Errorf("more: %+v", more)
	}
}
