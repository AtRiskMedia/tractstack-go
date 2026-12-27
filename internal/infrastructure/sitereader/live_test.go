package sitereader

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/webfetch"
)

// TestLive reads real sites: SITEREADER_LIVE="a.com b.org" go test -run TestLive -v.
func TestLive(t *testing.T) {
	addresses := strings.Fields(os.Getenv("SITEREADER_LIVE"))
	if len(addresses) == 0 {
		t.Skip("set SITEREADER_LIVE to read real sites")
	}
	for _, address := range addresses {
		start := time.Now()
		site, err := New(webfetch.New(20*time.Second)).Read(context.Background(), address)
		if err != nil {
			t.Logf("%s: %v in %s", address, err, time.Since(start).Round(time.Second))
			continue
		}
		words := 0
		var pages []string
		for _, page := range site.Pages {
			n := len(strings.Fields(page.Text))
			words += n
			pages = append(pages, strings.TrimPrefix(page.Address, "https://"))
		}
		t.Logf("%s: %d pages, %d words, %d pictures, %d links, lang %q, logo %s, fonts %v in %s\n%s\n%.300s", address, len(site.Pages), words, len(site.Pictures), len(site.Links), site.Language, site.Logo, site.Fonts, time.Since(start).Round(time.Second), strings.Join(pages, " "), site.Pages[0].Text)
	}
}
