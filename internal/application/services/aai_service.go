// Package services provides application-level services that orchestrate
// business logic and coordinate between repositories and domain entities.
package services

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/observability/logging"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/observability/performance"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
)

const (
	aaiGatewayBaseURL      = "https://llm-gateway.assemblyai.com"
	aaiDefaultModel        = "claude-sonnet-4-6"
	aaiDefaultMaxTokens    = 4000
	aaiDefaultTimeout      = 90 * time.Second
	aaiModelsCacheTTL      = time.Hour
	aaiModelsFetchTimeout  = 10 * time.Second
	aaiTemperatureParamKey = "temperature"
)

type AAIService struct {
	logger      *logging.ChanneledLogger
	perfTracker *performance.Tracker

	// gatewayBaseURL is the LLM Gateway origin used by Complete and Models.
	gatewayBaseURL string

	modelsMu        sync.Mutex
	modelsCache     map[string]GatewayModel
	modelsFetchedAt time.Time
}

func NewAAIService(logger *logging.ChanneledLogger, perfTracker *performance.Tracker) *AAIService {
	return &AAIService{
		logger:         logger,
		perfTracker:    perfTracker,
		gatewayBaseURL: aaiGatewayBaseURL,
	}
}

type AaiRequest struct {
	Prompt      string
	InputText   string
	FinalModel  string
	MaxTokens   int
	Temperature float64
}

type aaiMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type aaiPayload struct {
	Model       string       `json:"model"`
	Messages    []aaiMessage `json:"messages"`
	MaxTokens   int          `json:"max_tokens"`
	Temperature float64      `json:"temperature"`
}

type aaiResponse struct {
	Choices []struct {
		Message struct {
			Content string `json:"content"`
		} `json:"message"`
	} `json:"choices"`
}

func (s *AAIService) Aai(tenantCtx *tenant.Context, request AaiRequest) (any, error) {
	start := time.Now()
	marker := s.perfTracker.StartOperation("aai_service_aai", tenantCtx.TenantID)
	defer marker.Complete()
	s.logger.System().Debug("Executing AAI task", "tenantId", tenantCtx.TenantID)

	if !tenant.ModuleConnected(tenantCtx.Config, tenant.ModuleAAI) {
		s.logger.System().Warn("AAI API key not configured", "tenantId", tenantCtx.TenantID)
		return nil, fmt.Errorf("assembly AI API key not configured")
	}

	if request.InputText == "" || request.InputText == "..." {
		return nil, fmt.Errorf("input text is required")
	}

	if request.FinalModel == "" {
		request.FinalModel = "claude-sonnet-4-6"
	}
	if request.MaxTokens == 0 {
		request.MaxTokens = 4000
	}
	if request.Temperature == 0 {
		request.Temperature = 0.0
	}

	payload := aaiPayload{
		Model: request.FinalModel,
		Messages: []aaiMessage{
			{
				Role:    "user",
				Content: fmt.Sprintf("%s\n\n%s", request.Prompt, request.InputText),
			},
		},
		MaxTokens:   request.MaxTokens,
		Temperature: request.Temperature,
	}

	body, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("failed to marshal AAI request: %w", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://llm-gateway.assemblyai.com/v1/chat/completions", bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("failed to create HTTP request: %w", err)
	}

	req.Header.Set("Authorization", tenantCtx.Config.AAIAPIKey)
	req.Header.Set("Content-Type", "application/json")

	s.logger.System().Debug("Calling Assembly AI LLM Gateway", "tenantId", tenantCtx.TenantID, "model", request.FinalModel)

	client := &http.Client{}
	resp, err := client.Do(req)
	if err != nil {
		s.logger.System().Error("Assembly AI LLM Gateway call failed", "tenantId", tenantCtx.TenantID, "error", err.Error(), "duration", time.Since(start))
		return nil, fmt.Errorf("assembly AI API call failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		respBody, _ := io.ReadAll(resp.Body)
		s.logger.System().Error("Assembly AI API returned non-200", "status", resp.Status, "body", string(respBody))
		return nil, fmt.Errorf("assembly AI API returned status: %s", resp.Status)
	}

	var gatewayResp aaiResponse
	if err := json.NewDecoder(resp.Body).Decode(&gatewayResp); err != nil {
		return nil, fmt.Errorf("failed to decode gateway response: %w", err)
	}

	var responseContent string
	if len(gatewayResp.Choices) > 0 {
		responseContent = gatewayResp.Choices[0].Message.Content
	}

	var parsedResponse any
	if responseContent != "" {
		if err := json.Unmarshal([]byte(responseContent), &parsedResponse); err != nil {
			parsedResponse = responseContent
		}
	} else {
		parsedResponse = ""
	}

	s.logger.System().Info("Assembly AI LLM Gateway call successful", "tenantId", tenantCtx.TenantID, "duration", time.Since(start))
	marker.SetSuccess(true)
	s.logger.Perf().Info("Performance for AAI service call", "duration", marker.Duration, "tenantId", tenantCtx.TenantID, "success", true)

	return parsedResponse, nil
}

// GatewayModel is one model of the LLM Gateway's public model list.
type GatewayModel struct {
	ID                  string   `json:"id"`
	SupportedParameters []string `json:"supported_parameters"`
	ContextLength       int      `json:"context_length"`
	// RetirementDate is a Unix timestamp, or 0 when no retirement is planned.
	RetirementDate int64 `json:"retirement_date"`
}

// Supports reports whether the model lists the given request parameter.
func (m GatewayModel) Supports(parameter string) bool {
	return slices.Contains(m.SupportedParameters, parameter)
}

// Models returns the LLM Gateway's model list keyed by model id. The list is
// public (no key needed) and is cached for an hour. When a refresh fails and an
// earlier list is still held, that list is returned.
func (s *AAIService) Models() (map[string]GatewayModel, error) {
	s.modelsMu.Lock()
	defer s.modelsMu.Unlock()

	if s.modelsCache != nil && time.Since(s.modelsFetchedAt) < aaiModelsCacheTTL {
		return s.modelsCache, nil
	}

	models, err := s.fetchModels()
	if err != nil {
		if s.modelsCache != nil {
			s.logger.System().Warn("Could not refresh the LLM Gateway model list; using the cached one", "error", err.Error())
			return s.modelsCache, nil
		}
		return nil, err
	}

	s.modelsCache = models
	s.modelsFetchedAt = time.Now()
	return models, nil
}

func (s *AAIService) fetchModels() (map[string]GatewayModel, error) {
	ctx, cancel := context.WithTimeout(context.Background(), aaiModelsFetchTimeout)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.gatewayBaseURL+"/v1/models", nil)
	if err != nil {
		return nil, fmt.Errorf("failed to create models request: %w", err)
	}

	client := &http.Client{}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("LLM Gateway model list call failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("LLM Gateway model list returned status: %s", resp.Status)
	}

	var list struct {
		Data []GatewayModel `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&list); err != nil {
		return nil, fmt.Errorf("failed to decode LLM Gateway model list: %w", err)
	}

	models := make(map[string]GatewayModel, len(list.Data))
	for _, model := range list.Data {
		models[model.ID] = model
	}
	return models, nil
}

// Call is one prompt for Complete.
type Call struct {
	System string
	User   string
	// Model defaults to claude-sonnet-4-6.
	Model string
	// MaxTokens defaults to 4000. The gateway's own default is 1000, so it is
	// always sent.
	MaxTokens int
	// Temperature is sent only when set and the model supports it.
	Temperature *float64
	// Timeout covers the whole call, including a retry. It defaults to 90 s.
	Timeout time.Duration
}

// Completion is the result of Complete.
type Completion struct {
	Content   string
	RequestID string
}

type aaiCompletePayload struct {
	Model       string       `json:"model"`
	Messages    []aaiMessage `json:"messages"`
	MaxTokens   int          `json:"max_tokens"`
	Temperature *float64     `json:"temperature,omitempty"`
}

type aaiCompleteResponse struct {
	RequestID string `json:"request_id"`
	Choices   []struct {
		Message struct {
			Content string `json:"content"`
		} `json:"message"`
	} `json:"choices"`
}

// Complete sends a system and a user message to the LLM Gateway and returns the
// text of the reply. It drops temperature for a model that doesn't support it
// (or that couldn't be checked), and retries once on a 429 when the gateway's
// Retry-After fits within the timeout.
func (s *AAIService) Complete(tenantCtx *tenant.Context, call Call) (*Completion, error) {
	start := time.Now()
	marker := s.perfTracker.StartOperation("aai_service_complete", tenantCtx.TenantID)
	defer marker.Complete()

	if !tenant.ModuleConnected(tenantCtx.Config, tenant.ModuleAAI) {
		s.logger.System().Warn("AAI API key not configured", "tenantId", tenantCtx.TenantID)
		return nil, fmt.Errorf("assembly AI API key not configured")
	}

	if strings.TrimSpace(call.User) == "" {
		return nil, fmt.Errorf("a user message is required")
	}

	if call.Model == "" {
		call.Model = aaiDefaultModel
	}
	if call.MaxTokens == 0 {
		call.MaxTokens = aaiDefaultMaxTokens
	}
	if call.Timeout <= 0 {
		call.Timeout = aaiDefaultTimeout
	}

	payload := aaiCompletePayload{
		Model:     call.Model,
		MaxTokens: call.MaxTokens,
	}
	if call.System != "" {
		payload.Messages = append(payload.Messages, aaiMessage{Role: "system", Content: call.System})
	}
	payload.Messages = append(payload.Messages, aaiMessage{Role: "user", Content: call.User})

	params := []string{"max_tokens"}
	if call.Temperature != nil {
		models, err := s.Models()
		if err != nil {
			s.logger.System().Warn("Could not check the model's parameters; temperature is not sent", "tenantId", tenantCtx.TenantID, "model", call.Model, "error", err.Error())
		} else if model, ok := models[call.Model]; ok && model.Supports(aaiTemperatureParamKey) {
			payload.Temperature = call.Temperature
			params = append(params, aaiTemperatureParamKey)
		}
	}

	body, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("failed to marshal AAI request: %w", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), call.Timeout)
	defer cancel()

	s.logger.System().Debug("Calling Assembly AI LLM Gateway", "tenantId", tenantCtx.TenantID, "model", call.Model, "params", params)

	resp, err := s.postCompletion(ctx, tenantCtx.Config.AAIAPIKey, body)
	if err != nil {
		s.logger.System().Error("Assembly AI LLM Gateway call failed", "tenantId", tenantCtx.TenantID, "error", err.Error(), "duration", time.Since(start))
		return nil, fmt.Errorf("assembly AI API call failed: %w", err)
	}

	if resp.StatusCode == http.StatusTooManyRequests {
		wait, ok := retryAfterWithin(ctx, resp.Header.Get("Retry-After"))
		_, _ = io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
		if !ok {
			s.logger.System().Error("Assembly AI API rate limit reached and the wait doesn't fit the timeout", "tenantId", tenantCtx.TenantID, "model", call.Model)
			return nil, fmt.Errorf("assembly AI API returned status: %s", resp.Status)
		}

		s.logger.System().Warn("Assembly AI API rate limit reached; retrying once", "tenantId", tenantCtx.TenantID, "model", call.Model, "wait", wait)
		select {
		case <-time.After(wait):
		case <-ctx.Done():
			return nil, fmt.Errorf("assembly AI API call failed: %w", ctx.Err())
		}

		resp, err = s.postCompletion(ctx, tenantCtx.Config.AAIAPIKey, body)
		if err != nil {
			s.logger.System().Error("Assembly AI LLM Gateway call failed", "tenantId", tenantCtx.TenantID, "error", err.Error(), "duration", time.Since(start))
			return nil, fmt.Errorf("assembly AI API call failed: %w", err)
		}
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		respBody, _ := io.ReadAll(resp.Body)
		s.logger.System().Error("Assembly AI API returned non-200", "status", resp.Status, "body", string(respBody))
		return nil, fmt.Errorf("assembly AI API returned status: %s", resp.Status)
	}

	var gatewayResp aaiCompleteResponse
	if err := json.NewDecoder(resp.Body).Decode(&gatewayResp); err != nil {
		return nil, fmt.Errorf("failed to decode gateway response: %w", err)
	}

	completion := &Completion{RequestID: gatewayResp.RequestID}
	if len(gatewayResp.Choices) > 0 {
		completion.Content = gatewayResp.Choices[0].Message.Content
	}
	if strings.TrimSpace(completion.Content) == "" {
		return nil, fmt.Errorf("assembly AI API returned an empty response")
	}

	s.logger.System().Info("Assembly AI LLM Gateway call successful", "tenantId", tenantCtx.TenantID, "duration", time.Since(start))
	marker.SetSuccess(true)
	s.logger.Perf().Info("Performance for AAI service call", "duration", marker.Duration, "tenantId", tenantCtx.TenantID, "success", true)

	return completion, nil
}

func (s *AAIService) postCompletion(ctx context.Context, apiKey string, body []byte) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.gatewayBaseURL+"/v1/chat/completions", bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("failed to create HTTP request: %w", err)
	}

	req.Header.Set("Authorization", apiKey)
	req.Header.Set("Content-Type", "application/json")

	client := &http.Client{}
	return client.Do(req)
}

// retryAfterWithin parses a Retry-After header given in seconds and reports
// whether waiting that long still leaves time before the context's deadline.
func retryAfterWithin(ctx context.Context, header string) (time.Duration, bool) {
	seconds, err := strconv.ParseFloat(strings.TrimSpace(header), 64)
	if err != nil || seconds < 0 {
		return 0, false
	}
	wait := time.Duration(seconds * float64(time.Second))

	deadline, hasDeadline := ctx.Deadline()
	if hasDeadline && time.Until(deadline) <= wait {
		return 0, false
	}
	return wait, true
}

// StripHTMLFence removes a leading ```html fence and its closing fence from an
// LLM reply, leaving the HTML itself.
func StripHTMLFence(content string) string {
	trimmed := strings.TrimSpace(content)
	if !strings.HasPrefix(trimmed, "```html") {
		return trimmed
	}
	trimmed = strings.TrimPrefix(trimmed, "```html")
	trimmed = strings.TrimSpace(trimmed)
	trimmed = strings.TrimSuffix(trimmed, "```")
	return strings.TrimSpace(trimmed)
}
