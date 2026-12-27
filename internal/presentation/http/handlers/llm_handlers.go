// Package handlers provides HTTP request handlers for the presentation layer.
package handlers

import (
	"encoding/json"
	"net/http"
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/application/services"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/observability/logging"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
	"github.com/AtRiskMedia/tractstack-go/internal/presentation/http/middleware"
	"github.com/gin-gonic/gin"
)

// LLMHandlers holds the editor's text-generation handler.
type LLMHandlers struct {
	llmService *services.LLMService
	logger     *logging.ChanneledLogger
}

func NewLLMHandlers(llmService *services.LLMService, logger *logging.ChanneledLogger) *LLMHandlers {
	return &LLMHandlers{llmService: llmService, logger: logger}
}

// LLMGenerateRequest is the body of POST /api/v1/llm/generate. The model is
// chosen here, never by the browser.
type LLMGenerateRequest struct {
	System    string          `json:"system"`
	User      string          `json:"user" binding:"required"`
	MaxTokens int             `json:"max_tokens,omitempty"`
	Schema    json.RawMessage `json:"schema,omitempty"`
	// SchemaName names the schema; optional.
	SchemaName string `json:"schema_name,omitempty"`
}

// LLMErrorCode is how a failed text-generation call is named to a browser:
// "llm:<kind>:<vendor>". The browser turns it into words; no display text is
// sent for these.
func LLMErrorCode(llmErr *services.LLMError) string {
	return "llm:" + string(llmErr.Kind) + ":" + string(llmErr.Vendor)
}

// llmErrorStatus is the HTTP status of a failed text-generation call: 409 when
// the site's own settings are the cause (no key, a rejected key, no credit),
// 502 when the vendor or its reply is.
func llmErrorStatus(kind services.LLMErrorKind) int {
	switch kind {
	case services.LLMOff, services.LLMKey, services.LLMCredit:
		return http.StatusConflict
	}
	return http.StatusBadGateway
}

// respondLLMError answers a failed text-generation call. It reports false when
// err is not an *services.LLMError, and then writes nothing.
func respondLLMError(c *gin.Context, err error) bool {
	llmErr, ok := services.AsLLMError(err)
	if !ok {
		return false
	}
	c.JSON(llmErrorStatus(llmErr.Kind), gin.H{"success": false, "error": LLMErrorCode(llmErr)})
	return true
}

// writtenBody is a finished reply as the browser gets it. On a hosted site's points the
// counts are left out: with Claude's own prices they would say what a point costs.
func writtenBody(result *services.LLMResult) gin.H {
	body := gin.H{
		"response":   result.Content,
		"vendor":     result.Vendor,
		"model":      result.Model,
		"elapsed_ms": result.Elapsed.Milliseconds(),
	}
	if result.Vendor != tenant.ModuleIncluded {
		body["usage"] = gin.H{"input": result.InputTokens, "output": result.OutputTokens}
	}
	return body
}

// PostGenerate handles POST /api/v1/llm/generate: one system and one user
// message to the tenant's text model, answered with the finished reply.
func (h *LLMHandlers) PostGenerate(c *gin.Context) {
	tenantCtx, exists := middleware.GetTenantContext(c)
	if !exists {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "tenant context not found"})
		return
	}

	start := time.Now()

	var req LLMGenerateRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		h.logger.System().Warn("Invalid text generation request", "tenantId", tenantCtx.TenantID, "error", err.Error())
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "error": "Invalid request format"})
		return
	}
	if len(req.Schema) > 0 && !json.Valid(req.Schema) {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "error": "Invalid request format"})
		return
	}
	// A JSON null is "no schema".
	if string(req.Schema) == "null" {
		req.Schema = nil
	}

	result, err := h.llmService.Complete(tenantCtx, services.LLMCall{
		System:     req.System,
		User:       req.User,
		MaxTokens:  req.MaxTokens,
		Schema:     req.Schema,
		SchemaName: req.SchemaName,
	})
	if err != nil {
		if respondLLMError(c, err) {
			return
		}
		h.logger.System().Error("Text generation failed", "tenantId", tenantCtx.TenantID, "error", err.Error(), "duration", time.Since(start))
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "error": "llm:failed:"})
		return
	}

	h.logger.Perf().Info("Performance for PostGenerate request", "duration", time.Since(start), "tenantId", tenantCtx.TenantID, "success", true)

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data":    writtenBody(result),
	})
}
