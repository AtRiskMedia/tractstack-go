package services

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/sitereader"
)

// ErrKeyRejected is a key its vendor refused. Any other error of a key check means the
// vendor could not be asked, so nothing is known about the key.
var ErrKeyRejected = errors.New("the key was not accepted")

const vendorKeyCheckTimeout = 15 * time.Second

// VendorKeyChecker asks a vendor whether it accepts a key, with a read that sends and
// changes nothing. The base addresses are fields so that tests can point them elsewhere.
type VendorKeyChecker struct {
	ResendBase     string
	AssemblyAIBase string
	YouTubeBase    string
	Client         *http.Client
}

// NewVendorKeyChecker returns a checker that asks the vendors themselves.
func NewVendorKeyChecker() *VendorKeyChecker {
	return &VendorKeyChecker{
		ResendBase:     "https://api.resend.com",
		AssemblyAIBase: "https://api.assemblyai.com",
		YouTubeBase:    "https://www.googleapis.com/youtube/v3",
		Client:         &http.Client{Timeout: vendorKeyCheckTimeout},
	}
}

func (v *VendorKeyChecker) get(url, authorization string) (int, []byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), vendorKeyCheckTimeout)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return 0, nil, err
	}
	request.Header.Set("Authorization", authorization)
	response, err := v.Client.Do(request)
	if err != nil {
		return 0, nil, err
	}
	defer response.Body.Close()
	body, err := io.ReadAll(io.LimitReader(response.Body, 64<<10))
	if err != nil {
		return 0, nil, err
	}
	return response.StatusCode, body, nil
}

// CheckResendKey lists the account's domains. A key that may only send answers 401
// restricted_api_key, and is a good key: sending is all this site asks of it.
func (v *VendorKeyChecker) CheckResendKey(apiKey string) error {
	status, body, err := v.get(v.ResendBase+"/domains", "Bearer "+apiKey)
	if err != nil {
		return err
	}
	if status == http.StatusOK {
		return nil
	}
	var answer struct {
		Name string `json:"name"`
	}
	_ = json.Unmarshal(body, &answer)
	switch status {
	case http.StatusUnauthorized:
		if answer.Name == "restricted_api_key" {
			return nil
		}
		return ErrKeyRejected
	case http.StatusBadRequest, http.StatusForbidden:
		return ErrKeyRejected
	}
	return fmt.Errorf("resend answered %d", status)
}

// CheckYouTubeKey lists the languages YouTube knows. A key whose day is used up is a good
// key.
func (v *VendorKeyChecker) CheckYouTubeKey(apiKey string) error {
	ctx, cancel := context.WithTimeout(context.Background(), vendorKeyCheckTimeout)
	defer cancel()
	channel := sitereader.NewChannel(apiKey)
	channel.Base = v.YouTubeBase
	err := channel.Check(ctx)
	if errors.Is(err, sitereader.ErrChannelKey) {
		return ErrKeyRejected
	}
	return err
}

// CheckAssemblyAIKey lists one transcript.
func (v *VendorKeyChecker) CheckAssemblyAIKey(apiKey string) error {
	status, _, err := v.get(v.AssemblyAIBase+"/v2/transcript?limit=1", apiKey)
	if err != nil {
		return err
	}
	switch status {
	case http.StatusOK:
		return nil
	case http.StatusUnauthorized, http.StatusForbidden:
		return ErrKeyRejected
	}
	return fmt.Errorf("assemblyai answered %d", status)
}
