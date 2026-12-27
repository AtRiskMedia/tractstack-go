package services

import (
	"bufio"
	"bytes"
	"cmp"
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

// chatProvider answers through an OpenAI-style chat endpoint: AssemblyAI's LLM Gateway,
// OpenAI, or Google's Gemini. What differs between them is a field here.
type chatProvider struct {
	module  tenant.Module
	baseURL string
	// bearer sends the key as a bearer token; the gateway takes it raw.
	bearer bool
	// writes is the model for calls that name none, and plans the one for planning.
	writes, plans string
	// capField is what the endpoint calls the limit of a reply.
	capField string
	// spare is added to the limit, because these models think first and it counts.
	spare int
	// patience is how long an answer may take to begin before it is asked for again, up to
	// maxTries times in all. A vendor with patience is always asked for a stream, since a
	// whole reply begins only when it is finished.
	patience time.Duration
	// region asks the gateway for its list price.
	region string
}

const (
	openAIBaseURL = "https://api.openai.com"
	geminiBaseURL = "https://generativelanguage.googleapis.com/v1beta/openai"
	openAIModel   = "gpt-6.2-sol"
	geminiModel   = "gemini-4-hydrogen"
	thinkingSpare = 6000
	maxTries      = 3
)

func newGateway() *chatProvider {
	return &chatProvider{module: tenant.ModuleAAI, baseURL: gatewayBaseURL + "/v1", writes: gatewayDefaultModel, plans: claudePlanningModel, capField: "max_tokens", region: gatewayModelRegion}
}

func newOpenAI() *chatProvider {
	return &chatProvider{module: tenant.ModuleOpenAI, baseURL: openAIBaseURL + "/v1", bearer: true, writes: openAIModel, plans: openAIModel, capField: "max_completion_tokens", spare: thinkingSpare}
}

func newGemini() *chatProvider {
	return &chatProvider{module: tenant.ModuleGemini, baseURL: geminiBaseURL, bearer: true, writes: geminiModel, plans: geminiModel, capField: "max_tokens", spare: thinkingSpare, patience: 20 * time.Second}
}

func (p *chatProvider) vendor() tenant.Module { return p.module }
func (p *chatProvider) defaultModel() string  { return p.writes }
func (p *chatProvider) planningModel() string { return p.plans }

type gatewayMessage struct {
	Role    string `json:"role"`
	Content any    `json:"content"`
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
		InputTokens      int `json:"input_tokens"`
		OutputTokens     int `json:"output_tokens"`
		PromptTokens     int `json:"prompt_tokens"`
		CompletionTokens int `json:"completion_tokens"`
		TotalTokens      int `json:"total_tokens"`
	} `json:"usage"`
}

// tokens reads the counts by either of the names vendors give them.
func (r *gatewayResponse) tokens() (in, out int) {
	in = max(r.Usage.InputTokens, r.Usage.PromptTokens)
	// Google leaves its thinking out of the completion and charges for it; the total has it.
	return in, max(r.Usage.OutputTokens, r.Usage.CompletionTokens, r.Usage.TotalTokens-in)
}

// wrongKey reads Google's refusal of a key, which comes with status 400 (seen 2026-12-26:
// "Please pass a valid API key").
func wrongKey(body []byte) bool {
	return bytes.Contains(body, []byte("API_KEY_INVALID")) || bytes.Contains(body, []byte("API key not valid")) || bytes.Contains(body, []byte("valid API key"))
}

func noCredit(body []byte) bool {
	return bytes.Contains(body, []byte("insufficient_quota")) || bytes.Contains(body, []byte("credit_balance_exhausted"))
}

func (p *chatProvider) fail(kind LLMErrorKind, detail string) *LLMError {
	return &LLMError{Kind: kind, Vendor: p.module, Detail: detail}
}

// complete posts the call, retrying once on a 429 whose Retry-After fits
// within the deadline.
func (p *chatProvider) complete(ctx context.Context, apiKey string, call LLMCall) (*LLMResult, *LLMError) {
	payload := map[string]any{"model": call.Model, p.capField: call.MaxTokens + p.spare}
	if p.region != "" && !strings.HasPrefix(call.Model, "gpt-") {
		payload["model_region"] = p.region
	}
	// A model a recipe names itself is sent no effort, unless the call asks for one.
	if call.Model == p.writes || call.Effort != "" {
		payload["reasoning_effort"] = gatewayDefaultEffort
	}
	var messages []gatewayMessage
	if call.System != "" {
		messages = append(messages, gatewayMessage{Role: "system", Content: call.System})
	}
	if len(call.Pictures) == 0 {
		messages = append(messages, gatewayMessage{Role: "user", Content: call.User})
	} else {
		var parts []map[string]any
		for _, picture := range call.Pictures {
			parts = append(parts, map[string]any{"type": "text", "text": picture.Label},
				map[string]any{"type": "image_url", "image_url": map[string]string{"url": "data:" + picture.Type + ";base64," + picture.Data}})
		}
		messages = append(messages, gatewayMessage{Role: "user", Content: append(parts, map[string]any{"type": "text", "text": call.User})})
	}
	payload["messages"] = messages
	if len(call.Schema) > 0 {
		payload["response_format"] = gatewayResponseFormat{
			Type:       "json_schema",
			JSONSchema: gatewayJSONSchema{Name: call.SchemaName, Schema: call.Schema, Strict: true},
		}
	}
	streams := call.OnText != nil || p.patience > 0
	if streams {
		payload["stream"] = true
		payload["stream_options"] = map[string]bool{"include_usage": true}
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, p.fail(LLMFailed, "could not build the request: "+err.Error())
	}

	resp, err := p.post(ctx, apiKey, body)
	if err != nil {
		return nil, p.transportError(ctx, err)
	}

	// OpenAI says "no credit" with the same status as "too fast"; only the body tells.
	if resp.StatusCode == http.StatusTooManyRequests && p.module == tenant.ModuleOpenAI {
		said, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		resp.Body.Close()
		if noCredit(said) {
			return nil, p.fail(LLMCredit, strings.TrimSpace(string(said)))
		}
		resp.Body = io.NopCloser(bytes.NewReader(said))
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
		kind := gatewayStatusKind(resp.StatusCode)
		// Google answers a wrong key with 400.
		if wrongKey(respBody) {
			kind = LLMKey
		}
		return nil, p.fail(kind, fmt.Sprintf("%s: %s", resp.Status, strings.TrimSpace(string(respBody))))
	}

	if streams {
		return p.streamed(ctx, resp.Body, call)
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

	in, out := reply.tokens()
	return &LLMResult{
		Content:      choice.Message.Content,
		Model:        reply.Model,
		RequestID:    reply.RequestID,
		InputTokens:  in,
		OutputTokens: out,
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
	case http.StatusTooManyRequests, http.StatusServiceUnavailable:
		return LLMBusy
	}
	return LLMFailed
}

func (p *chatProvider) transportError(ctx context.Context, err error) *LLMError {
	if ctx.Err() != nil {
		return p.fail(LLMTimeout, err.Error())
	}
	return p.fail(LLMFailed, err.Error())
}

// post sends the call, and again when the vendor is overloaded or does not begin to answer.
func (p *chatProvider) post(ctx context.Context, apiKey string, body []byte) (*http.Response, error) {
	if p.patience == 0 {
		return p.send(ctx, apiKey, body)
	}
	for try := 1; ; try++ {
		waiting, stop := context.WithCancel(ctx)
		last := try == maxTries
		var patience *time.Timer
		if !last {
			patience = time.AfterFunc(p.patience, stop)
		}
		resp, err := p.send(waiting, apiKey, body)
		begun := patience == nil || patience.Stop()
		if err == nil && begun && (last || resp.StatusCode != http.StatusServiceUnavailable) {
			resp.Body = &closing{resp.Body, stop}
			return resp, nil
		}
		if err == nil {
			_ = resp.Body.Close()
		}
		stop()
		if err != nil && (last || begun || ctx.Err() != nil) {
			return nil, err
		}
		select {
		case <-time.After(time.Duration(try) * time.Second):
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}

// closing ends a call's context with its body.
type closing struct {
	io.ReadCloser
	stop context.CancelFunc
}

func (c *closing) Close() error {
	defer c.stop()
	return c.ReadCloser.Close()
}

func (p *chatProvider) send(ctx context.Context, apiKey string, body []byte) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, p.baseURL+"/chat/completions", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	p.sign(req, apiKey)
	req.Header.Set("Content-Type", "application/json")
	return http.DefaultClient.Do(req)
}

func (p *chatProvider) sign(req *http.Request, apiKey string) {
	if p.bearer {
		apiKey = "Bearer " + apiKey
	}
	req.Header.Set("Authorization", apiKey)
}

// streamed reads a reply as it is written.
func (p *chatProvider) streamed(ctx context.Context, body io.Reader, call LLMCall) (*LLMResult, *LLMError) {
	result, finish := &LLMResult{}, ""
	var text strings.Builder
	lines := bufio.NewScanner(body)
	lines.Buffer(make([]byte, 64<<10), 8<<20)
	for lines.Scan() {
		data, ok := strings.CutPrefix(lines.Text(), "data:")
		if data = strings.TrimSpace(data); !ok || data == "" || data == "[DONE]" {
			continue
		}
		var event struct {
			gatewayResponse
			ID      string `json:"id"`
			Choices []struct {
				FinishReason string `json:"finish_reason"`
				Delta        struct {
					Content string `json:"content"`
				} `json:"delta"`
			} `json:"choices"`
			Error json.RawMessage `json:"error"`
		}
		if err := json.Unmarshal([]byte(data), &event); err != nil {
			return nil, p.fail(LLMFailed, "could not read the stream: "+err.Error())
		}
		if len(event.Error) > 0 && string(event.Error) != "null" {
			return nil, p.fail(LLMFailed, string(event.Error))
		}
		if event.Model != "" {
			result.Model = event.Model
		}
		if id := cmp.Or(event.RequestID, event.ID); id != "" {
			result.RequestID = id
		}
		if in, out := event.tokens(); in > 0 {
			result.InputTokens, result.OutputTokens = in, out
		}
		for _, choice := range event.Choices {
			finish = cmp.Or(choice.FinishReason, finish)
			if choice.Delta.Content != "" {
				text.WriteString(choice.Delta.Content)
				if call.OnText != nil {
					call.OnText(text.String())
				}
			}
		}
	}
	if err := lines.Err(); err != nil {
		return nil, p.transportError(ctx, err)
	}
	if kind, finished := gatewayFinishKind(finish); !finished {
		return nil, p.fail(kind, "finish_reason "+strconv.Quote(finish))
	}
	result.Content = text.String()
	if result.InputTokens == 0 {
		// The vendor did not say. Four characters a token is near enough to keep an account.
		result.InputTokens = (len(call.System)+len(call.User)+len(call.Schema))/4 + 700*len(call.Pictures)
		result.OutputTokens = text.Len() / 3
	}
	return result, nil
}

// modelIDs reads the vendor's list. The gateway's is public; the others need the key.
func (p *chatProvider) modelIDs(ctx context.Context, apiKey string) (map[string]time.Time, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, p.baseURL+"/models", nil)
	if err != nil {
		return nil, err
	}
	if p.bearer {
		p.sign(req, apiKey)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("model list call failed: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		said, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		if gatewayStatusKind(resp.StatusCode) == LLMKey || wrongKey(said) {
			return nil, p.fail(LLMKey, resp.Status)
		}
		return nil, fmt.Errorf("model list returned status: %s", resp.Status)
	}

	var list struct {
		Data []struct {
			ID string `json:"id"`
			// RetirementDate is a Unix timestamp, or 0 when none is planned.
			RetirementDate int64 `json:"retirement_date"`
		} `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&list); err != nil {
		return nil, fmt.Errorf("failed to decode model list: %w", err)
	}

	models := make(map[string]time.Time, len(list.Data))
	for _, model := range list.Data {
		var retires time.Time
		if model.RetirementDate != 0 {
			retires = time.Unix(model.RetirementDate, 0).UTC()
		}
		models[strings.TrimPrefix(model.ID, "models/")] = retires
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
