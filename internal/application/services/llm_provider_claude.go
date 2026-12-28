package services

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
	"github.com/AtRiskMedia/tractstack-go/pkg/config"
	"github.com/anthropics/anthropic-sdk-go/v2"
	"github.com/anthropics/anthropic-sdk-go/v2/option"
)

// claudeDefaultModel is the model Claude answers with when a call names none.
const claudeDefaultModel = "claude-sonnet-5-5"

// claudePlanningModel is the model for calls that plan.
const claudePlanningModel = "claude-opus-5-5"

// claudeProvider answers through the Claude API with the tenant's own key, or, when it is
// the one included with a hosted site, through the site's host.
type claudeProvider struct {
	// baseURL is empty for the Claude API itself; tests point it at a server.
	baseURL string
	// included says the site's host makes the calls: no key is sent, the site proves
	// itself with the provisioning secret, and the address is the site's own (call.host).
	included bool
}

func (p *claudeProvider) vendor() tenant.Module {
	if p.included {
		return tenant.ModuleIncluded
	}
	return tenant.ModuleClaude
}
func (p *claudeProvider) defaultModel() string  { return claudeDefaultModel }
func (p *claudeProvider) planningModel() string { return claudePlanningModel }

// client builds a client for one tenant's key. Nothing is read from the
// server's environment: a tenant's calls use that tenant's key and the Claude
// API, whatever ANTHROPIC_* variables the host happens to hold.
func (p *claudeProvider) client(apiKey string, call LLMCall) anthropic.Client {
	opts := []option.RequestOption{option.WithoutEnvironmentDefaults()}
	if p.included {
		// WithAPIKey would send an Authorization header even for an empty key.
		opts = append(opts, option.WithHeader("X-Provisioning-Secret", config.ProvisioningSecret), option.WithHeader("X-Tenant-ID", call.site))
		if call.Draft {
			opts = append(opts, option.WithHeader("X-Draft", "1"))
		}
		opts = append(opts, option.WithBaseURL(call.host+"/ai"))
	} else {
		opts = append(opts, option.WithAPIKey(apiKey))
		if p.baseURL != "" {
			opts = append(opts, option.WithBaseURL(p.baseURL))
		}
	}
	return anthropic.NewClient(opts...)
}

func (p *claudeProvider) fail(kind LLMErrorKind, detail string) *LLMError {
	return &LLMError{Kind: kind, Vendor: p.vendor(), Detail: detail}
}

// complete streams one message and returns it whole. Streaming keeps a long
// reply from tripping an HTTP timeout; the caller still gets one result.
//
// Thinking is off. These calls are single replies of HTML or JSON, and thinking
// counts against max_tokens, so with it off each cap means the length of the
// reply. On claude-sonnet-5-5 "between_tools" is the setting that turns it off;
// "disabled" is refused there. No other model takes it, so another model named by a call
// is sent no setting; and a call that asks to think is sent none either.
func (p *claudeProvider) complete(ctx context.Context, apiKey string, call LLMCall) (*LLMResult, *LLMError) {
	betweenTools := anthropic.NewThinkingConfigBetweenToolsParam()
	params := anthropic.MessageNewParams{
		Model:     anthropic.Model(call.Model),
		MaxTokens: int64(call.MaxTokens),
	}
	if !call.Think && (call.Model == claudeDefaultModel || call.Effort == "") {
		params.Thinking = anthropic.ThinkingConfigParamUnion{OfBetweenTools: &betweenTools}
	}
	var blocks []anthropic.ContentBlockParamUnion
	for _, picture := range call.Pictures {
		blocks = append(blocks, anthropic.NewTextBlock(picture.Label), anthropic.NewImageBlockBase64(picture.Type, picture.Data))
	}
	params.Messages = []anthropic.MessageParam{anthropic.NewUserMessage(append(blocks, anthropic.NewTextBlock(call.User))...)}
	if call.System != "" {
		params.System = []anthropic.TextBlockParam{{Text: call.System}}
	}
	if len(call.Schema) > 0 {
		var schema map[string]any
		if err := json.Unmarshal(call.Schema, &schema); err != nil {
			return nil, p.fail(LLMFailed, "the schema is not a JSON object: "+err.Error())
		}
		params.OutputConfig = anthropic.OutputConfigParam{
			Format: anthropic.JSONOutputFormatParam{Schema: schema},
		}
	}
	if call.Effort != "" {
		params.OutputConfig.Effort = anthropic.OutputConfigEffort(call.Effort)
	}

	client := p.client(apiKey, call)
	stream := client.Messages.NewStreaming(ctx, params)
	message := anthropic.Message{}
	var soFar strings.Builder
	for stream.Next() {
		event := stream.Current()
		if err := message.Accumulate(event); err != nil {
			return nil, p.fail(LLMFailed, "could not read the stream: "+err.Error())
		}
		if call.OnText != nil && event.Delta.Text != "" {
			soFar.WriteString(event.Delta.Text)
			call.OnText(soFar.String())
		}
	}
	if err := stream.Err(); err != nil {
		return nil, p.classify(ctx, err)
	}

	switch message.StopReason {
	case anthropic.StopReasonEndTurn, anthropic.StopReasonStopSequence:
	case anthropic.StopReasonMaxTokens, anthropic.StopReasonModelContextWindowExceeded:
		return nil, p.fail(LLMTruncated, "stop_reason "+string(message.StopReason))
	case anthropic.StopReasonRefusal:
		return nil, p.fail(LLMRefused, "stop_reason refusal")
	default:
		return nil, p.fail(LLMFailed, "stop_reason "+string(message.StopReason))
	}

	// Text is read by block type, never by position: a reply may hold other blocks.
	var text strings.Builder
	for _, block := range message.Content {
		if textBlock, ok := block.AsAny().(anthropic.TextBlock); ok {
			text.WriteString(textBlock.Text)
		}
	}

	return &LLMResult{
		Content:      text.String(),
		Model:        string(message.Model),
		RequestID:    message.ID,
		InputTokens:  int(message.Usage.InputTokens),
		OutputTokens: int(message.Usage.OutputTokens),
	}, nil
}

// classify turns an SDK error into a kind by the API's own error type.
func (p *claudeProvider) classify(ctx context.Context, err error) *LLMError {
	if ctx.Err() != nil || errors.Is(err, context.DeadlineExceeded) {
		return p.fail(LLMTimeout, err.Error())
	}
	var apiErr *anthropic.Error
	if errors.As(err, &apiErr) {
		switch apiErr.Type() {
		case anthropic.ErrorTypeAuthenticationError, anthropic.ErrorTypePermissionError:
			return p.fail(LLMKey, apiErr.Error())
		case anthropic.ErrorTypeBillingError:
			return p.fail(LLMCredit, apiErr.Error())
		case anthropic.ErrorTypeRateLimitError, anthropic.ErrorTypeOverloadedError:
			return p.fail(LLMBusy, apiErr.Error())
		case anthropic.ErrorTypeTimeoutError:
			return p.fail(LLMTimeout, apiErr.Error())
		}
		return p.fail(LLMFailed, apiErr.Error())
	}
	if p.included {
		// The host is not there. It will be again.
		return p.fail(LLMBusy, err.Error())
	}
	return p.fail(LLMFailed, err.Error())
}

// modelIDs lists the models the key can call, with the day each is scheduled
// to retire.
func (p *claudeProvider) modelIDs(ctx context.Context, apiKey string) (map[string]time.Time, error) {
	if p.included {
		// A host takes these two and no other.
		return map[string]time.Time{claudeDefaultModel: {}, claudePlanningModel: {}}, nil
	}
	client := p.client(apiKey, LLMCall{})
	models := make(map[string]time.Time)
	pager := client.Models.ListAutoPaging(ctx, anthropic.ModelListParams{})
	for pager.Next() {
		model := pager.Current()
		models[model.ID] = model.RetiresAt
	}
	if err := pager.Err(); err != nil {
		return nil, p.classify(ctx, err)
	}
	return models, nil
}
