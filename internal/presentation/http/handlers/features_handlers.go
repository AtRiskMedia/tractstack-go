package handlers

import (
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
	"github.com/AtRiskMedia/tractstack-go/internal/presentation/http/middleware"
	"github.com/gin-gonic/gin"
)

// FeatureStatus is one feature as the Capabilities panel shows it. Enabled is what the
// site obeys: the switch is on and nothing is missing.
type FeatureStatus struct {
	ID            tenant.Feature  `json:"id"`
	Enabled       bool            `json:"enabled"`
	SwitchOn      bool            `json:"switchOn"`
	Prerequisites []tenant.Module `json:"prerequisites"`
	Missing       []tenant.Module `json:"missing"`
}

// FeaturesResponse is the answer of GET and PUT /api/v1/config/features.
type FeaturesResponse struct {
	Modules  map[tenant.Module]bool `json:"modules"`
	Features []FeatureStatus        `json:"features"`
}

// buildFeaturesResponse reads every module and feature from the registry.
func buildFeaturesResponse(cfg *tenant.Config) FeaturesResponse {
	response := FeaturesResponse{
		Modules:  make(map[tenant.Module]bool, len(tenant.Modules)),
		Features: make([]FeatureStatus, 0, len(tenant.Features)),
	}
	for _, module := range tenant.Modules {
		response.Modules[module] = tenant.ModuleConnected(cfg, module)
	}
	for _, feature := range tenant.Features {
		response.Features = append(response.Features, FeatureStatus{
			ID:            feature,
			Enabled:       tenant.FeatureEnabled(cfg, feature),
			SwitchOn:      tenant.FeatureSwitchOn(cfg, feature),
			Prerequisites: tenant.FeaturePrerequisites(feature),
			Missing:       tenant.MissingModules(cfg, feature),
		})
	}
	return response
}

// GetFeatures handles GET /api/v1/config/features
func (h *ConfigHandlers) GetFeatures(c *gin.Context) {
	tenantCtx, exists := middleware.GetTenantContext(c)
	if !exists {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "tenant context not found"})
		return
	}
	c.JSON(http.StatusOK, buildFeaturesResponse(tenantCtx.Config))
}

// UpdateFeature handles PUT /api/v1/config/features: it stores one feature's switch and
// returns what is stored. Turning a feature on is refused while a module it needs is not
// connected; turning it off is always allowed.
func (h *ConfigHandlers) UpdateFeature(c *gin.Context) {
	tenantCtx, exists := middleware.GetTenantContext(c)
	if !exists {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "tenant context not found"})
		return
	}

	var request struct {
		Feature tenant.Feature `json:"feature"`
		Enabled *bool          `json:"enabled"`
	}
	if err := c.ShouldBindJSON(&request); err != nil || request.Enabled == nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid request format"})
		return
	}

	// The prerequisite check runs on the published config, inside the update. A refused
	// or failed update stores and publishes nothing.
	updated, err := h.configService.UpdateAdvanced(tenantCtx, func(cfg *tenant.Config) error {
		if *request.Enabled {
			if missing := tenant.MissingModules(cfg, request.Feature); len(missing) > 0 {
				names := make([]string, 0, len(missing))
				for _, module := range missing {
					names = append(names, string(module))
				}
				return &featureRequestError{body: gin.H{
					"error":   fmt.Sprintf("%s cannot be enabled: not connected: %s", request.Feature, strings.Join(names, ", ")),
					"missing": missing,
				}}
			}
		}
		if err := tenant.SetFeatureSwitch(cfg, request.Feature, *request.Enabled); err != nil {
			return &featureRequestError{body: gin.H{"error": err.Error()}}
		}
		return nil
	})
	if err != nil {
		var requestErr *featureRequestError
		if errors.As(err, &requestErr) {
			c.JSON(http.StatusBadRequest, requestErr.body)
			return
		}
		h.logger.System().Error("Failed to store a feature switch", "tenantId", tenantCtx.TenantID, "feature", request.Feature, "error", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to store the feature switch"})
		return
	}

	c.JSON(http.StatusOK, buildFeaturesResponse(updated))
}

// featureRequestError is a refused feature switch, answered 400 with body.
type featureRequestError struct {
	body gin.H
}

func (e *featureRequestError) Error() string {
	if message, ok := e.body["error"].(string); ok {
		return message
	}
	return "feature switch refused"
}
