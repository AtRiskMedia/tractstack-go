package sitereader

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"
)

// Video is one public video of a channel.
type Video struct {
	ID        string `json:"id"`
	Title     string `json:"title"`
	Text      string `json:"text"`
	Published string `json:"published"`
	Length    string `json:"length"`
	// Picture is the id of its thumbnail among the pictures, when it has a wide one.
	Picture string `json:"picture"`
}

var (
	// ErrChannelKey is a key YouTube refused.
	ErrChannelKey = errors.New("YouTube did not accept the key")
	// ErrChannelQuota is a day's reads used up. The key is good.
	ErrChannelQuota = errors.New("YouTube has answered all it will today")
)

// ProblemCustomURL is an address of the old /c/ kind, which YouTube cannot look up.
const ProblemCustomURL Problem = "custom-url"

const (
	channelVideos  = 50
	videoTextLimit = 1200
)

// Channel reads a YouTube channel through YouTube's own API: public videos only, and no
// counts of any kind.
type Channel struct {
	// Base is the API's address; tests set another.
	Base string
	Key  string
	// Token is a signed-in owner's, used in place of a key for their own channel.
	Token string
	http  *http.Client
}

// NewChannel makes a channel reader with an API key.
func NewChannel(key string) *Channel {
	return &Channel{Base: "https://www.googleapis.com/youtube/v3", Key: key, http: &http.Client{Timeout: 20 * time.Second}}
}

var (
	handlePattern  = regexp.MustCompile(`^@[\p{L}\p{N}._·-]{3,60}$`)
	channelPattern = regexp.MustCompile(`^UC[A-Za-z0-9_-]{22}$`)
)

// ChannelQuery turns what a person types into how the API is asked for a channel. ok is
// false for what is not a channel at all, so it can be read as a website.
func ChannelQuery(typed string) (query url.Values, ok bool, err error) {
	typed = strings.TrimSpace(typed)
	if handlePattern.MatchString(typed) {
		return url.Values{"forHandle": {typed}}, true, nil
	}
	address, parseErr := url.Parse(NormaliseAddress(typed))
	if parseErr != nil || address.Host == "" {
		return nil, false, nil
	}
	host := strings.TrimPrefix(siteHost(address), "m.")
	if host != "youtube.com" && host != "youtu.be" {
		return nil, false, nil
	}
	parts := strings.Split(strings.Trim(address.Path, "/"), "/")
	switch {
	case handlePattern.MatchString(parts[0]):
		return url.Values{"forHandle": {parts[0]}}, true, nil
	case len(parts) > 1 && parts[0] == "channel" && channelPattern.MatchString(parts[1]):
		return url.Values{"id": {parts[1]}}, true, nil
	case len(parts) > 1 && parts[0] == "user":
		return url.Values{"forUsername": {parts[1]}}, true, nil
	case len(parts) > 1 && parts[0] == "c":
		return nil, true, &Error{ProblemCustomURL, errors.New("a /c/ address")}
	}
	return nil, true, &Error{ProblemAddress, errors.New("not a channel's address")}
}

func (c *Channel) get(ctx context.Context, resource string, query url.Values, into any) error {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, c.Base+"/"+resource+"?"+query.Encode(), nil)
	if err != nil {
		return err
	}
	// In a header and never in the address, which errors and logs repeat.
	if c.Token != "" {
		request.Header.Set("Authorization", "Bearer "+c.Token)
	} else {
		request.Header.Set("X-Goog-Api-Key", c.Key)
	}
	response, err := c.http.Do(request)
	if err != nil {
		return &Error{ProblemUnreachable, err}
	}
	defer func() { _ = response.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(response.Body, 8<<20))
	if err != nil {
		return &Error{ProblemUnreachable, err}
	}
	if response.StatusCode == http.StatusOK {
		return json.Unmarshal(body, into)
	}
	reason := strings.ToLower(string(body[:min(len(body), 4000)]))
	switch {
	case strings.Contains(reason, "quotaexceeded") || strings.Contains(reason, "ratelimitexceeded") || response.StatusCode == http.StatusTooManyRequests:
		return ErrChannelQuota
	case response.StatusCode == http.StatusBadRequest || response.StatusCode == http.StatusUnauthorized || response.StatusCode == http.StatusForbidden:
		return ErrChannelKey
	}
	return &Error{ProblemUnreachable, fmt.Errorf("YouTube answered %d", response.StatusCode)}
}

// Check asks for one thing with the key, to learn whether YouTube accepts it.
func (c *Channel) Check(ctx context.Context) error {
	err := c.get(ctx, "i18nLanguages", url.Values{"part": {"snippet"}, "hl": {"en"}}, &struct{}{})
	if errors.Is(err, ErrChannelQuota) {
		return nil
	}
	return err
}

type thumbnails map[string]struct {
	URL   string `json:"url"`
	Width int    `json:"width"`
}

// widest is the largest thumbnail that is wide: the small ones have black bars.
func (t thumbnails) widest() string {
	best, width := "", 0
	for _, name := range []string{"maxres", "medium"} {
		if picture, ok := t[name]; ok && picture.Width > width {
			best, width = picture.URL, picture.Width
		}
	}
	return best
}

// Read reads a channel as a site: its own words on one page, its videos, their pictures.
func (c *Channel) Read(ctx context.Context, query url.Values) (*Site, []Video, error) {
	ctx, cancel := context.WithTimeout(ctx, totalTime)
	defer cancel()
	var channels struct {
		Items []struct {
			ID      string `json:"id"`
			Snippet struct {
				Title           string     `json:"title"`
				Description     string     `json:"description"`
				CustomURL       string     `json:"customUrl"`
				DefaultLanguage string     `json:"defaultLanguage"`
				Thumbnails      thumbnails `json:"thumbnails"`
			} `json:"snippet"`
			ContentDetails struct {
				RelatedPlaylists struct {
					Uploads string `json:"uploads"`
				} `json:"relatedPlaylists"`
			} `json:"contentDetails"`
			BrandingSettings struct {
				Image struct {
					Banner string `json:"bannerExternalUrl"`
				} `json:"image"`
			} `json:"brandingSettings"`
		} `json:"items"`
	}
	ask := url.Values{"part": {"snippet,contentDetails,brandingSettings"}}
	for name, values := range query {
		ask[name] = values
	}
	if err := c.get(ctx, "channels", ask, &channels); err != nil {
		return nil, nil, err
	}
	if len(channels.Items) == 0 {
		return nil, nil, &Error{ProblemUnreachable, errors.New("no such channel")}
	}
	channel := channels.Items[0]
	address := "https://www.youtube.com/channel/" + channel.ID
	if channel.Snippet.CustomURL != "" {
		address = "https://www.youtube.com/" + channel.Snippet.CustomURL
	}
	site := &Site{Address: address, Language: strings.ToLower(channel.Snippet.DefaultLanguage), Fonts: []string{}, Colours: []string{}}
	site.Links = []Link{{Label: channel.Snippet.Title + " on YouTube", Address: address}}
	picture := func(from, alt, near string) string {
		if from == "" || len(site.Pictures) >= MaxPictures {
			return ""
		}
		id := fmt.Sprintf("p%d", len(site.Pictures)+1)
		site.Pictures = append(site.Pictures, Picture{ID: id, Address: from, Alt: clip(alt, 200), Near: clip(near, 200), Page: address})
		return id
	}
	if icon, ok := channel.Snippet.Thumbnails["high"]; ok {
		site.Logo = picture(icon.URL, "Channel picture", channel.Snippet.Title)
	}
	if banner := channel.BrandingSettings.Image.Banner; banner != "" {
		picture(banner+"=w1707-fcrop64=1,00005a57ffffa5a8-k-c0xffffffff-no-nd-rj", "Channel banner", channel.Snippet.Title)
	}

	var uploads struct {
		Items []struct {
			ContentDetails struct {
				VideoID string `json:"videoId"`
			} `json:"contentDetails"`
		} `json:"items"`
	}
	if playlist := channel.ContentDetails.RelatedPlaylists.Uploads; playlist != "" {
		if err := c.get(ctx, "playlistItems", url.Values{"part": {"contentDetails"}, "playlistId": {playlist}, "maxResults": {fmt.Sprint(channelVideos)}}, &uploads); err != nil {
			var missing *Error
			if !errors.As(err, &missing) {
				return nil, nil, err
			}
		}
	}
	videos := []Video{}
	var ids []string
	for _, item := range uploads.Items {
		if item.ContentDetails.VideoID != "" {
			ids = append(ids, item.ContentDetails.VideoID)
		}
	}
	if len(ids) > 0 {
		var listed struct {
			Items []struct {
				ID      string `json:"id"`
				Snippet struct {
					Title       string     `json:"title"`
					Description string     `json:"description"`
					PublishedAt string     `json:"publishedAt"`
					Language    string     `json:"defaultAudioLanguage"`
					Thumbnails  thumbnails `json:"thumbnails"`
				} `json:"snippet"`
				ContentDetails struct {
					Duration string `json:"duration"`
				} `json:"contentDetails"`
				Status struct {
					Privacy    string `json:"privacyStatus"`
					Embeddable bool   `json:"embeddable"`
				} `json:"status"`
			} `json:"items"`
		}
		if err := c.get(ctx, "videos", url.Values{"part": {"snippet,contentDetails,status"}, "id": {strings.Join(ids, ",")}}, &listed); err != nil {
			return nil, nil, err
		}
		for _, item := range listed.Items {
			// The uploads list holds private and unlisted videos too, for whoever owns them.
			if item.Status.Privacy != "public" {
				continue
			}
			if site.Language == "" {
				site.Language = strings.ToLower(item.Snippet.Language)
			}
			videos = append(videos, Video{
				ID: item.ID, Title: squash(item.Snippet.Title), Text: clip(strings.TrimSpace(item.Snippet.Description), videoTextLimit),
				Published: item.Snippet.PublishedAt, Length: item.ContentDetails.Duration,
				Picture: picture(item.Snippet.Thumbnails.widest(), "Still from "+item.Snippet.Title, item.Snippet.Title),
			})
		}
	}
	slices.SortStableFunc(videos, func(a, b Video) int { return strings.Compare(b.Published, a.Published) })

	var text strings.Builder
	fmt.Fprintf(&text, "# %s\n\n%s\n\n## Videos, newest first\n\n", channel.Snippet.Title, strings.TrimSpace(channel.Snippet.Description))
	for _, video := range videos {
		fmt.Fprintf(&text, "### %s\n\nVideo %s, published %.10s", video.Title, video.ID, video.Published)
		if video.Picture != "" {
			fmt.Fprintf(&text, " ⟦%s⟧", video.Picture)
		}
		fmt.Fprintf(&text, "\n\n%s\n\n", video.Text)
	}
	site.Pages = []Page{{Address: address, Title: channel.Snippet.Title, Description: clip(squash(channel.Snippet.Description), 300), Text: clip(text.String(), 60_000)}}
	if channel.Snippet.Description == "" && len(videos) == 0 {
		return nil, nil, &Error{ProblemEmpty, errors.New("a channel with nothing public")}
	}
	return site, videos, nil
}
