package sitereader

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

func TestChannelQuery(t *testing.T) {
	for typed, want := range map[string]string{
		"@bikes":                                "forHandle=%40bikes",
		"https://www.youtube.com/@bikes/videos": "forHandle=%40bikes",
		"youtube.com/@bikes":                    "forHandle=%40bikes",
		"m.youtube.com/user/bikes":              "forUsername=bikes",
		"https://youtube.com/channel/UC" + strings.Repeat("a", 22): "id=UC" + strings.Repeat("a", 22),
	} {
		query, ok, err := ChannelQuery(typed)
		if !ok || err != nil || query.Encode() != want {
			t.Errorf("%s: %s, %v, %v", typed, query.Encode(), ok, err)
		}
	}
	for _, typed := range []string{"bikes.example", "", "notyoutube.com/@x", "youtube.com.evil.example/@bikes"} {
		if _, ok, _ := ChannelQuery(typed); ok {
			t.Errorf("%q is taken for a channel", typed)
		}
	}
	var problem *Error
	if _, ok, err := ChannelQuery("youtube.com/c/Bikes"); !ok || !errors.As(err, &problem) || problem.Problem != ProblemCustomURL {
		t.Errorf("a /c/ address: %v %v", ok, err)
	}
	if _, ok, err := ChannelQuery("https://www.youtube.com/watch?v=x"); !ok || err == nil {
		t.Errorf("a video's address: %v %v", ok, err)
	}
}

func TestReadsAChannel(t *testing.T) {
	status, reason := 200, ""
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Goog-Api-Key") != "secret" || strings.Contains(r.URL.String(), "secret") || strings.Contains(r.URL.RawQuery, "statistics") {
			t.Errorf("asked %s with the key in %q", r.URL, r.Header.Get("X-Goog-Api-Key"))
		}
		if status != 200 {
			w.WriteHeader(status)
			fmt.Fprint(w, reason)
			return
		}
		switch r.URL.Path {
		case "/channels":
			fmt.Fprint(w, `{"items":[{"id":"UC1","snippet":{"title":"Bikes","description":"We ride.","customUrl":"@bikes","thumbnails":{"high":{"url":"https://i.example/icon.jpg","width":800}}},"contentDetails":{"relatedPlaylists":{"uploads":"UU1"}},"brandingSettings":{"image":{"bannerExternalUrl":"https://i.example/banner"}}}]}`)
		case "/playlistItems":
			fmt.Fprint(w, `{"items":[{"contentDetails":{"videoId":"a"}},{"contentDetails":{"videoId":"b"}},{"contentDetails":{"videoId":"c"}},{"contentDetails":{"videoId":"d"}}]}`)
		case "/videos":
			fmt.Fprint(w, `{"items":[
				{"id":"a","snippet":{"title":"Old","publishedAt":"2024-01-01T00:00:00Z","thumbnails":{"high":{"url":"https://i.example/bars.jpg","width":480}}},"status":{"privacyStatus":"public"}},
				{"id":"b","snippet":{"title":"Private plans","publishedAt":"2026-01-01T00:00:00Z"},"status":{"privacyStatus":"private"}},
				{"id":"c","snippet":{"title":"Unlisted cut","publishedAt":"2026-01-01T00:00:00Z"},"status":{"privacyStatus":"unlisted"}},
				{"id":"d","snippet":{"title":"New","description":"About lamps.","publishedAt":"2026-02-01T00:00:00Z","defaultAudioLanguage":"fr","thumbnails":{"medium":{"url":"https://i.example/m.jpg","width":320},"maxres":{"url":"https://i.example/x.jpg","width":1280}}},"status":{"privacyStatus":"public"}}]}`)
		}
	}))
	defer server.Close()
	reader := NewChannel("secret")
	reader.Base = server.URL
	query, _, _ := ChannelQuery("@bikes")
	site, videos, err := reader.Read(t.Context(), query)
	if err != nil {
		t.Fatal(err)
	}
	text := site.Pages[0].Text
	if len(videos) != 2 || videos[0].ID != "d" || videos[1].Picture != "" || strings.Contains(text, "Private") || strings.Contains(text, "Unlisted") {
		t.Errorf("videos %+v\n%s", videos, text)
	}
	if len(site.Pictures) != 3 || site.Pictures[2].Address != "https://i.example/x.jpg" || videos[0].Picture != "p3" || site.Logo != "p1" || site.Language != "fr" || site.Address != "https://www.youtube.com/@bikes" {
		t.Errorf("site %+v", site)
	}
	for body, want := range map[string]error{`{"error":{"errors":[{"reason":"quotaExceeded"}]}}`: ErrChannelQuota, `{"error":{"message":"API key not valid"}}`: ErrChannelKey} {
		status, reason = 403, body
		if _, _, err := reader.Read(t.Context(), query); !errors.Is(err, want) || strings.Contains(fmt.Sprint(err), "secret") {
			t.Errorf("%s: %v", body, err)
		}
		if err := reader.Check(t.Context()); errors.Is(want, ErrChannelQuota) != (err == nil) {
			t.Errorf("checking a key with %s: %v", body, err)
		}
	}
}

// TestLiveChannel reads real channels with the key in the file YOUTUBE_KEY_FILE names.
func TestLiveChannel(t *testing.T) {
	file, handles := os.Getenv("YOUTUBE_KEY_FILE"), strings.Fields(os.Getenv("SITEREADER_CHANNELS"))
	if file == "" || len(handles) == 0 {
		t.Skip("set YOUTUBE_KEY_FILE and SITEREADER_CHANNELS to read real channels")
	}
	key, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	reader := NewChannel(strings.TrimSpace(string(key)))
	for _, handle := range handles {
		query, _, err := ChannelQuery(handle)
		if err != nil {
			t.Fatal(err)
		}
		site, videos, err := reader.Read(t.Context(), query)
		if err != nil {
			t.Logf("%s: %v", handle, err)
			continue
		}
		t.Logf("%s: %q, %d videos, %d pictures, lang %q", handle, site.Pages[0].Title, len(videos), len(site.Pictures), site.Language)
	}
}
