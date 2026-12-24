package services

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
)

const (
	gatewayBaseURL = "https://llm-gateway.assemblyai.com"
	// gatewayDefaultModel is the model the gateway answers with when a call
	// names none: the same model the Claude provider uses.
	gatewayDefaultModel = "claude-sonnet-5-5"
	// gatewayDefaultEffort is sent with the default model. On the gateway that
	// model thinks unless told how hard to, thinking counts against max_tokens,
	// and it cannot be turned off there (reasoning_effort refuses "none";
	// measured 2026-12-24: with nothing sent, 528 of 616 output tokens of one
	// short answer were thinking). At "low" the editor's token caps keep meaning
	// "length of the reply": over 216 measured calls the largest reply used 41%
	// of its cap and none was cut off. A model a recipe names itself is sent no
	// effort: what it accepts is not known here.
	gatewayDefaultEffort = "low"
	// gatewayModelRegion asks for global routing: the same model at list price.
	// Left out, the gateway routes in-region and charges 10% more.
	gatewayModelRegion = "global"
)

// gatewayProvider answers through AssemblyAI's LLM Gateway, an OpenAI-style
// chat endpoint. The key is sent raw in the Authorization header.
type gatewayProvider struct {
	baseURL string
}

func (p *gatewayProvider) vendor() tenant.Module { return tenant.ModuleAAI }
func (p *gatewayProvider) defaultModel() string  { return gatewayDefaultModel }

type gatewayMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type gatewayJSONSchema struct {
	Name   string          `json:"name"`
	Schema json.RawMessage `json:"schema"`
	Strict bool            `json:"strict"`
}

type gatewayResponseFormat struct {
	Type       string            `json:"type"`
	JSONSchema gatewayJSONSchema `json:"json_schema"`
}

type gatewayPayload struct {
	Model           string                 `json:"model"`
	Messages        []gatewayMessage       `json:"messages"`
	MaxTokens       int                    `json:"max_tokens"`
	ModelRegion     string                 `json:"model_region,omitempty"`
	ReasoningEffort string                 `json:"reasoning_effort,omitempty"`
	ResponseFormat  *gatewayResponseFormat `json:"response_format,omitempty"`
}

type gatewayResponse struct {
	RequestID string `json:"request_id"`
	Model     string `json:"model"`
	Choices   []struct {
		FinishReason string `json:"finish_reason"`
		Message      struct {
			Content string `json:"content"`
		} `json:"message"`
	} `json:"choices"`
	Usage struct {
		InputTokens  int `json:"input_tokens"`
		OutputTokens int `json:"output_tokens"`
	} `json:"usage"`
}

func (p *gatewayProvider) fail(kind LLMErrorKind, detail string) *LLMError {
	return &LLMError{Kind: kind, Vendor: tenant.ModuleAAI, Detail: detail}
}

// complete posts the call, retrying once on a 429 whose Retry-After fits
// within the deadline.
func (p *gatewayProvider) complete(ctx context.Context, apiKey string, call LLMCall) (*LLMResult, *LLMError) {
	payload := gatewayPayload{
		Model:       call.Model,
		MaxTokens:   call.MaxTokens,
		ModelRegion: gatewayModelRegion,
	}
	if call.Model == gatewayDefaultModel {
		payload.ReasoningEffort = gatewayDefaultEffort
	}
	if call.System != "" {
		payload.Messages = append(payload.Messages, gatewayMessage{Role: "system", Content: call.System})
	}
	payload.Messages = append(payload.Messages, gatewayMessage{Role: "user", Content: call.User})
	if len(call.Schema) > 0 {
		payload.ResponseFormat = &gatewayResponseFormat{
			Type:       "json_schema",
			JSONSchema: gatewayJSONSchema{Name: call.SchemaName, Schema: call.Schema, Strict: true},
		}
	}

	body, err := json.Marshal(payload)
	if err != nil {
		return nil, p.fail(LLMFailed, "could not build the request: "+err.Error())
	}

	resp, err := p.post(ctx, apiKey, body)
	if err != nil {
		return nil, p.transportError(ctx, err)
	}

	if resp.StatusCode == http.StatusTooManyRequests {
		wait, ok := retryAfterWithin(ctx, resp.Header.Get("Retry-After"))
		_, _ = io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
		if !ok {
			return nil, p.fail(LLMBusy, "rate limited and the wait does not fit the timeout")
		}
		select {
		case <-time.After(wait):
		case <-ctx.Done():
			return nil, p.fail(LLMTimeout, ctx.Err().Error())
		}
		resp, err = p.post(ctx, apiKey, body)
		if err != nil {
			return nil, p.transportError(ctx, err)
		}
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		respBody, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return nil, p.fail(gatewayStatusKind(resp.StatusCode), fmt.Sprintf("%s: %s", resp.Status, strings.TrimSpace(string(respBody))))
	}

	var reply gatewayResponse
	if err := json.NewDecoder(resp.Body).Decode(&reply); err != nil {
		return nil, p.transportError(ctx, fmt.Errorf("could not read the reply: %w", err))
	}
	if len(reply.Choices) == 0 {
		return nil, p.fail(LLMFailed, "the reply held no choice")
	}

	choice := reply.Choices[0]
	if kind, finished := gatewayFinishKind(choice.FinishReason); !finished {
		return nil, p.fail(kind, "finish_reason "+strconv.Quote(choice.FinishReason))
	}

	return &LLMResult{
		Content:      choice.Message.Content,
		Model:        reply.Model,
		RequestID:    reply.RequestID,
		InputTokens:  reply.Usage.InputTokens,
		OutputTokens: reply.Usage.OutputTokens,
	}, nil
}

// gatewayFinishKind reads a finish_reason. The gateway passes on the model's
// own word: Claude models say end_turn and max_tokens where others say stop
// and length. An unknown or missing reason is not a finished reply.
func gatewayFinishKind(reason string) (LLMErrorKind, bool) {
	switch reason {
	case "end_turn", "stop", "stop_sequence":
		return "", true
	case "max_tokens", "length", "model_context_window_exceeded":
		return LLMTruncated, false
	case "refusal", "content_filter", "safety":
		return LLMRefused, false
	}
	return LLMFailed, false
}

func gatewayStatusKind(status int) LLMErrorKind {
	switch status {
	case http.StatusUnauthorized, http.StatusForbidden:
		return LLMKey
	case http.StatusPaymentRequired:
		return LLMCredit
	case http.StatusTooManyRequests:
		return LLMBusy
	}
	return LLMFailed
}

func (p *gatewayProvider) transportError(ctx context.Context, err error) *LLMError {
	if ctx.Err() != nil {
		return p.fail(LLMTimeout, err.Error())
	}
	return p.fail(LLMFailed, err.Error())
}

func (p *gatewayProvider) post(ctx context.Context, apiKey string, body []byte) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, p.baseURL+"/v1/chat/completions", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", apiKey)
	req.Header.Set("Content-Type", "application/json")
	return http.DefaultClient.Do(req)
}

// modelIDs reads the gateway's public model list (no key needed).
func (p *gatewayProvider) modelIDs(ctx context.Context, _ string) (map[string]time.Time, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, p.baseURL+"/v1/models", nil)
	if err != nil {
		return nil, err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("LLM Gateway model list call failed: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("LLM Gateway model list returned status: %s", resp.Status)
	}

	var list struct {
		Data []struct {
			ID string `json:"id"`
			// RetirementDate is a Unix timestamp, or 0 when none is planned.
			RetirementDate int64 `json:"retirement_date"`
		} `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&list); err != nil {
		return nil, fmt.Errorf("failed to decode LLM Gateway model list: %w", err)
	}

	models := make(map[string]time.Time, len(list.Data))
	for _, model := range list.Data {
		var retires time.Time
		if model.RetirementDate != 0 {
			retires = time.Unix(model.RetirementDate, 0).UTC()
		}
		models[model.ID] = retires
	}
	return models, nil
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
