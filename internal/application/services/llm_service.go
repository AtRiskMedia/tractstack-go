package services

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/observability/logging"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
)

const (
	llmDefaultMaxTokens   = 4000
	llmDefaultTimeout     = 90 * time.Second
	llmModelsCacheTTL     = time.Hour
	llmModelsFetchTimeout = 10 * time.Second
	llmDefaultSchemaName  = "reply"
)

// LLMCall is one request for text: a system message, a user message and the
// limits of the reply.
type LLMCall struct {
	System string
	User   string
	// Model defaults to the answering vendor's default model.
	Model string
	// MaxTokens defaults to 4000.
	MaxTokens int
	// Timeout covers the whole call, including a retry. It defaults to 90 s.
	Timeout time.Duration
	// Schema is a JSON schema the reply must match. Nil asks for free text.
	Schema json.RawMessage
	// SchemaName names the schema for vendors that want a name.
	SchemaName string
}

// LLMResult is a finished reply. A reply that was cut off or declined is never
// returned as a result: it is an *LLMError.
type LLMResult struct {
	Content      string
	Vendor       tenant.Module
	Model        string
	RequestID    string
	InputTokens  int
	OutputTokens int
	Elapsed      time.Duration
}

// LLMErrorKind says why a call gave no usable reply. The browser turns a kind
// into words; Go never sends display text for one.
type LLMErrorKind string

const (
	// LLMTruncated: the reply stopped at the token limit.
	LLMTruncated LLMErrorKind = "truncated"
	// LLMRefused: the model declined the request.
	LLMRefused LLMErrorKind = "refused"
	// LLMKey: the vendor rejected the API key.
	LLMKey LLMErrorKind = "key"
	// LLMCredit: the vendor account has no credit.
	LLMCredit LLMErrorKind = "credit"
	// LLMBusy: the vendor is rate limiting or overloaded.
	LLMBusy LLMErrorKind = "busy"
	// LLMTimeout: no reply came within the call's timeout.
	LLMTimeout LLMErrorKind = "timeout"
	// LLMOff: the tenant has no key for text generation.
	LLMOff LLMErrorKind = "off"
	// LLMFailed: anything else.
	LLMFailed LLMErrorKind = "failed"
)

// LLMError is a call that gave no usable reply.
type LLMError struct {
	Kind   LLMErrorKind
	Vendor tenant.Module
	// Detail is for the log. It is never sent to a browser.
	Detail string
}

func (e *LLMError) Error() string {
	if e.Vendor == "" {
		return fmt.Sprintf("text generation: %s", e.Kind)
	}
	if e.Detail == "" {
		return fmt.Sprintf("text generation by %s: %s", e.Vendor, e.Kind)
	}
	return fmt.Sprintf("text generation by %s: %s: %s", e.Vendor, e.Kind, e.Detail)
}

// AsLLMError returns err as an *LLMError when it is one.
func AsLLMError(err error) (*LLMError, bool) {
	var llmErr *LLMError
	if errors.As(err, &llmErr) {
		return llmErr, true
	}
	return nil, false
}

// llmProvider is one vendor's way of answering a call. It returns the reply as
// the vendor gave it; the service strips fences and logs.
type llmProvider interface {
	vendor() tenant.Module
	defaultModel() string
	complete(ctx context.Context, apiKey string, call LLMCall) (*LLMResult, *LLMError)
	// modelIDs lists the models the vendor offers, with the day each retires
	// (zero for none).
	modelIDs(ctx context.Context, apiKey string) (map[string]time.Time, error)
}

type llmModelList struct {
	models    map[string]time.Time
	fetchedAt time.Time
}

// LLMService writes text for a tenant through whichever vendor the tenant's
// keys select (tenant.TextVendor): Claude when its key is set, AssemblyAI's
// LLM Gateway otherwise. The vendor is chosen once per call from the keys; a
// failed call is never retried on the other vendor.
type LLMService struct {
	logger  *logging.ChanneledLogger
	gateway *gatewayProvider
	claude  *claudeProvider

	modelsMu sync.Mutex
	models   map[string]llmModelList
}

func NewLLMService(logger *logging.ChanneledLogger) *LLMService {
	return &LLMService{
		logger:  logger,
		gateway: &gatewayProvider{baseURL: gatewayBaseURL},
		claude:  &claudeProvider{},
		models:  make(map[string]llmModelList),
	}
}

// NewLLMServiceWithEndpoints is NewLLMService with the two vendors' base URLs
// given, for tests in other packages. An empty URL keeps the vendor's own.
func NewLLMServiceWithEndpoints(logger *logging.ChanneledLogger, gatewayURL, claudeURL string) *LLMService {
	service := NewLLMService(logger)
	if gatewayURL != "" {
		service.gateway.baseURL = gatewayURL
	}
	service.claude.baseURL = claudeURL
	return service
}

// provider returns the vendor that answers for a tenant and its key.
func (s *LLMService) provider(cfg *tenant.Config) (llmProvider, string, bool) {
	vendor, ok := tenant.TextVendor(cfg)
	if !ok {
		return nil, "", false
	}
	if vendor == tenant.ModuleClaude {
		return s.claude, cfg.ClaudeAPIKey, true
	}
	return s.gateway, cfg.AAIAPIKey, true
}

// Complete sends a system and a user message and returns the finished reply.
// Free text has any code fence around it removed; a schema reply is returned
// as the vendor gave it. Every failure is an *LLMError.
func (s *LLMService) Complete(tenantCtx *tenant.Context, call LLMCall) (*LLMResult, error) {
	start := time.Now()

	provider, apiKey, ok := s.provider(tenantCtx.Config)
	if !ok {
		s.logger.System().Warn("No key for text generation", "tenantId", tenantCtx.TenantID)
		return nil, &LLMError{Kind: LLMOff}
	}
	vendor := provider.vendor()

	if strings.TrimSpace(call.User) == "" {
		return nil, &LLMError{Kind: LLMFailed, Vendor: vendor, Detail: "a user message is required"}
	}
	if call.Model == "" {
		call.Model = provider.defaultModel()
	}
	if call.MaxTokens == 0 {
		call.MaxTokens = llmDefaultMaxTokens
	}
	if call.Timeout <= 0 {
		call.Timeout = llmDefaultTimeout
	}
	if len(call.Schema) > 0 && call.SchemaName == "" {
		call.SchemaName = llmDefaultSchemaName
	}

	ctx, cancel := context.WithTimeout(context.Background(), call.Timeout)
	defer cancel()

	s.logger.System().Debug("Calling the text model", "tenantId", tenantCtx.TenantID, "vendor", vendor, "model", call.Model, "maxTokens", call.MaxTokens, "schema", len(call.Schema) > 0)

	result, llmErr := provider.complete(ctx, apiKey, call)
	elapsed := time.Since(start)
	if llmErr != nil {
		// A deadline that passed is a timeout whatever the vendor's client called it.
		if ctx.Err() != nil && llmErr.Kind == LLMFailed {
			llmErr.Kind = LLMTimeout
		}
		s.logger.System().Error("Text model call failed", "tenantId", tenantCtx.TenantID, "vendor", vendor, "model", call.Model, "kind", llmErr.Kind, "detail", llmErr.Detail, "duration", elapsed)
		s.logger.Perf().Info("Performance for text model call", "duration", elapsed, "tenantId", tenantCtx.TenantID, "vendor", vendor, "model", call.Model, "success", false, "kind", llmErr.Kind)
		return nil, llmErr
	}

	if len(call.Schema) == 0 {
		result.Content = StripFence(result.Content)
	}
	if strings.TrimSpace(result.Content) == "" {
		s.logger.System().Error("Text model returned an empty reply", "tenantId", tenantCtx.TenantID, "vendor", vendor, "model", call.Model, "duration", elapsed)
		return nil, &LLMError{Kind: LLMFailed, Vendor: vendor, Detail: "empty reply"}
	}
	result.Vendor = vendor
	if result.Model == "" {
		result.Model = call.Model
	}
	result.Elapsed = elapsed

	s.logger.System().Info("Text model call finished", "tenantId", tenantCtx.TenantID, "vendor", vendor, "model", result.Model, "inputTokens", result.InputTokens, "outputTokens", result.OutputTokens, "duration", elapsed)
	s.logger.Perf().Info("Performance for text model call", "duration", elapsed, "tenantId", tenantCtx.TenantID, "vendor", vendor, "model", result.Model, "inputTokens", result.InputTokens, "outputTokens", result.OutputTokens, "success", true)

	return result, nil
}

// Models returns the models of the vendor that answers for a tenant, with the
// day each retires, and that vendor. The list is cached for an hour per vendor
// and key. When a refresh fails and an earlier list is held, that list is
// returned.
func (s *LLMService) Models(tenantCtx *tenant.Context) (map[string]time.Time, tenant.Module, error) {
	provider, apiKey, ok := s.provider(tenantCtx.Config)
	if !ok {
		return nil, "", &LLMError{Kind: LLMOff}
	}
	vendor := provider.vendor()
	cacheKey := string(vendor) + "\x00" + apiKey

	s.modelsMu.Lock()
	defer s.modelsMu.Unlock()

	held, has := s.models[cacheKey]
	if has && time.Since(held.fetchedAt) < llmModelsCacheTTL {
		return held.models, vendor, nil
	}

	ctx, cancel := context.WithTimeout(context.Background(), llmModelsFetchTimeout)
	defer cancel()
	models, err := provider.modelIDs(ctx, apiKey)
	if err != nil {
		if has {
			s.logger.System().Warn("Could not refresh the model list; using the cached one", "vendor", vendor, "error", err.Error())
			return held.models, vendor, nil
		}
		return nil, vendor, err
	}

	s.models[cacheKey] = llmModelList{models: models, fetchedAt: time.Now()}
	return models, vendor, nil
}

// CheckClaudeKey asks Claude to list its models with a key. It returns nil for
// a key Claude accepts, an *LLMError of kind LLMKey for one it rejects, and
// another kind when Claude could not be asked.
func (s *LLMService) CheckClaudeKey(apiKey string) error {
	ctx, cancel := context.WithTimeout(context.Background(), llmModelsFetchTimeout)
	defer cancel()
	if _, err := s.claude.modelIDs(ctx, apiKey); err != nil {
		if llmErr, ok := AsLLMError(err); ok {
			return llmErr
		}
		return &LLMError{Kind: LLMFailed, Vendor: tenant.ModuleClaude, Detail: err.Error()}
	}
	return nil
}

// VendorName is a vendor's name in a message.
func VendorName(vendor tenant.Module) string {
	switch vendor {
	case tenant.ModuleClaude:
		return "Claude"
	case tenant.ModuleAAI:
		return "AssemblyAI"
	}
	return string(vendor)
}

// StripFence removes one code fence around an LLM reply (``` with any language
// word, and its closing fence), leaving what is inside. A reply without a
// leading fence is returned trimmed.
func StripFence(content string) string {
	trimmed := strings.TrimSpace(content)
	if !strings.HasPrefix(trimmed, "```") {
		return trimmed
	}
	firstLineEnd := strings.IndexByte(trimmed, '\n')
	if firstLineEnd < 0 {
		return trimmed
	}
	// The opening line is the fence and at most one language word.
	if strings.ContainsAny(strings.TrimSpace(trimmed[3:firstLineEnd]), " \t<>{}") {
		return trimmed
	}
	body := strings.TrimSpace(trimmed[firstLineEnd+1:])
	body = strings.TrimSuffix(body, "```")
	return strings.TrimSpace(body)
}
