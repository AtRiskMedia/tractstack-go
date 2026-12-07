package handlers

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/application/services"
	"github.com/AtRiskMedia/tractstack-go/internal/domain/entities/content"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/caching/adapters"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/caching/types"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/observability/logging"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/utilities"
	"github.com/AtRiskMedia/tractstack-go/internal/presentation/http/middleware"
	"github.com/gin-gonic/gin"
)

// AnalyticsHandlers contains all analytics-related HTTP handlers
type AnalyticsHandlers struct {
	analyticsService          *services.AnalyticsService
	dashboardAnalyticsService *services.DashboardAnalyticsService
	epinetAnalyticsService    *services.EpinetAnalyticsService
	leadAnalyticsService      *services.LeadAnalyticsService
	contentAnalyticsService   *services.ContentAnalyticsService
	warmingService            *services.WarmingService
	tenantManager             *tenant.Manager
	logger                    *logging.ChanneledLogger
}

// NewAnalyticsHandlers creates analytics handlers with injected dependencies
func NewAnalyticsHandlers(
	analyticsService *services.AnalyticsService,
	dashboardAnalyticsService *services.DashboardAnalyticsService,
	epinetAnalyticsService *services.EpinetAnalyticsService,
	leadAnalyticsService *services.LeadAnalyticsService,
	contentAnalyticsService *services.ContentAnalyticsService,
	warmingService *services.WarmingService,
	tenantManager *tenant.Manager,
	logger *logging.ChanneledLogger,
) *AnalyticsHandlers {
	return &AnalyticsHandlers{
		analyticsService:          analyticsService,
		dashboardAnalyticsService: dashboardAnalyticsService,
		epinetAnalyticsService:    epinetAnalyticsService,
		leadAnalyticsService:      leadAnalyticsService,
		contentAnalyticsService:   contentAnalyticsService,
		warmingService:            warmingService,
		tenantManager:             tenantManager,
		logger:                    logger,
	}
}

// HandleEpinetSankey handles GET /api/v1/analytics/epinets/:id
func (h *AnalyticsHandlers) HandleEpinetSankey(c *gin.Context) {
	tenantCtx, exists := middleware.GetTenantContext(c)
	if !exists {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "tenant context not found"})
		return
	}

	start := time.Now()
	h.logger.Analytics().Debug("Received epinet analytics request", "method", c.Request.Method, "path", c.Request.URL.Path)

	epinetID := c.Param("id")
	startHour, endHour, err := parseTimeRange(c)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	_, epinetIDs, err := h.getEpinets(tenantCtx)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to get epinet IDs"})
		return
	}
	if !slices.Contains(epinetIDs, epinetID) {
		c.JSON(http.StatusNotFound, gin.H{"error": "epinet not found"})
		return
	}

	ready, refreshing := h.rangeReady(c, tenantCtx, []string{epinetID}, startHour, endHour, gin.H{
		"epinet":             gin.H{"status": "loading"},
		"userCounts":         []services.UserCount{},
		"hourlyNodeActivity": services.NewHourlyActivity(),
	})
	if !ready {
		return
	}

	filters := h.parseSankeyFilters(c, tenantCtx.TenantID, startHour, endHour)

	epinet, availableFilters, err := h.epinetAnalyticsService.ComputeEpinetSankey(tenantCtx, epinetID, filters)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	userCounts, err := h.analyticsService.GetFilteredVisitorCounts(tenantCtx, epinetID, filters.VisitorType, startHour, endHour)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	hourlyNodeActivity, err := h.contentAnalyticsService.GetHourlyNodeActivity(tenantCtx, epinetID, startHour, endHour)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	h.logger.Analytics().Info("Epinet analytics request completed", "epinetId", epinetID, "startHour", startHour, "endHour", endHour, "duration", time.Since(start))
	h.logger.Perf().Info("Performance for HandleEpinetSankey request", "duration", time.Since(start), "tenantId", tenantCtx.TenantID, "success", true)

	body := gin.H{
		"epinet":             epinet,
		"hourlyNodeActivity": hourlyNodeActivity,
		"availableFilters":   availableFilters,
	}
	setUserCounts(body, userCounts)
	respondAnalytics(c, body, refreshing)
}

// parseSankeyFilters reads the journey filters both journey handlers take:
// visitorType (default "all"), userId (one visitor) and appliedFilters (a JSON list
// of belief filters; a value that does not parse is logged and ignored).
func (h *AnalyticsHandlers) parseSankeyFilters(c *gin.Context, tenantID string, startHour, endHour int) services.SankeyFilters {
	filters := services.SankeyFilters{
		VisitorType:    c.DefaultQuery("visitorType", "all"),
		SelectedUserID: c.Query("userId"),
		StartHour:      startHour,
		EndHour:        endHour,
	}
	if appliedFiltersJSON := c.Query("appliedFilters"); appliedFiltersJSON != "" {
		if err := json.Unmarshal([]byte(appliedFiltersJSON), &filters.AppliedFilters); err != nil {
			h.logger.Analytics().Warn("Failed to parse appliedFilters JSON", "error", err, "tenantId", tenantID)
			filters.AppliedFilters = nil
		}
	}
	return filters
}

// primaryEpinetID picks the one epinet whose journey, user list and hourly activity
// /analytics/all answers with: the promoted epinet (the lowest id if several are
// promoted), else the lowest id. The public widget picks by the same rule.
func primaryEpinetID(epinets []*content.EpinetNode) string {
	primary := ""
	promoted := false
	for _, epinet := range epinets {
		if epinet == nil {
			continue
		}
		switch {
		case primary == "",
			epinet.Promoted && !promoted,
			epinet.Promoted == promoted && epinet.ID < primary:
			primary = epinet.ID
			promoted = epinet.Promoted
		}
	}
	return primary
}

// maxUserCounts caps the userCounts list (20 pages of the user picker).
const maxUserCounts = 1000

// setUserCounts puts the visitor counts (already sorted, highest first) in the
// body, keeping the first maxUserCounts and setting userCountsTruncated when it cut.
func setUserCounts(body gin.H, userCounts []services.UserCount) {
	if len(userCounts) > maxUserCounts {
		userCounts = userCounts[:maxUserCounts]
		body["userCountsTruncated"] = true
	}
	body["userCounts"] = userCounts
}

// respondAnalytics answers 200 with the body, adding a top-level "refreshing": true
// when it was computed from older bins while a refresh runs. It is a separate field:
// every UI caller treats status "refreshing" as still loading.
func respondAnalytics(c *gin.Context, body gin.H, refreshing bool) {
	if refreshing {
		body["refreshing"] = true
	}
	c.JSON(http.StatusOK, body)
}

// maxAnalyticsEndHour is the largest endHour served: one hour newer than the oldest
// startHour, so the range always holds at least one hour.
const maxAnalyticsEndHour = utilities.MaxAnalyticsHour - 1

// parseTimeRange reads startHour (default 168) and endHour (default 0), as hour
// offsets back from now. A value that is not an int is an error ("invalid
// startHour" or "invalid endHour"; callers answer 400). Numbers are clamped before
// the ordering fix, so endHour + 1 cannot overflow: a negative startHour becomes
// 168 and a negative endHour 0, endHour is at most 672 and startHour at most 673,
// and a startHour not older than endHour becomes endHour + 1.
func parseTimeRange(c *gin.Context) (int, int, error) {
	startHour, err := strconv.Atoi(c.DefaultQuery("startHour", "168"))
	if err != nil {
		return 0, 0, errors.New("invalid startHour")
	}
	endHour, err := strconv.Atoi(c.DefaultQuery("endHour", "0"))
	if err != nil {
		return 0, 0, errors.New("invalid endHour")
	}

	if startHour < 0 {
		startHour = 168
	}
	if endHour < 0 {
		endHour = 0
	}
	endHour = min(endHour, maxAnalyticsEndHour)
	startHour = min(startHour, utilities.MaxAnalyticsHour)
	if startHour <= endHour {
		startHour = endHour + 1
	}

	return startHour, endHour, nil
}

// getEpinets returns the tenant's epinets and their ids.
func (h *AnalyticsHandlers) getEpinets(tenantCtx *tenant.Context) ([]*content.EpinetNode, []string, error) {
	epinetRepo := tenantCtx.EpinetRepo()
	epinets, err := epinetRepo.FindAll(tenantCtx.TenantID)
	if err != nil {
		return nil, nil, err
	}
	var ids []string
	for _, e := range epinets {
		if e != nil {
			ids = append(ids, e.ID)
		}
	}
	return epinets, ids, nil
}

// rangeReady records the analytics request (for the idle eviction) and reports
// whether the request can be answered from the cache. When every bin is cached and
// fresh it is ready. Otherwise it asks for a warm; if any bin of the range exists it
// is still ready, with refreshing true (stale data while the warm runs, also while
// backing off). With no bin at all it writes the answer itself: the loading body,
// or 503 while the tenant backs off after a failed warm.
func (h *AnalyticsHandlers) rangeReady(c *gin.Context, tenantCtx *tenant.Context, epinetIDs []string, startHour, endHour int, loading gin.H) (ready, refreshing bool) {
	tenantCtx.CacheManager.TouchAnalyticsRequest(tenantCtx.TenantID)
	status := tenantCtx.CacheManager.GetRangeCacheStatus(tenantCtx.TenantID, epinetIDs, startHour, endHour)
	if status.Action == "proceed" {
		return true, false
	}
	started := h.startWarm(tenantCtx, startHour, status)
	if status.FoundAny {
		return true, true
	}
	if started == services.WarmBackingOff {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "analytics are temporarily unavailable"})
		return false, false
	}
	c.JSON(http.StatusOK, loading)
	return false, false
}

// startWarm asks the warming service for one background warm of the tenant: the
// recent-hours refresh for a gap within the newest hours, the full warm otherwise.
func (h *AnalyticsHandlers) startWarm(tenantCtx *tenant.Context, startHour int, status types.RangeCacheStatus) services.WarmStart {
	tenantID := tenantCtx.TenantID
	return h.warmingService.StartWarm(tenantID, status, func() error {
		bgCtx, err := h.tenantManager.NewContextFromID(tenantID)
		if err != nil {
			return fmt.Errorf("failed to create background context: %w", err)
		}
		defer func() {
			if err := bgCtx.Close(); err != nil {
				h.logger.System().Error("Failed to close background context after warming", "error", err, "tenantId", bgCtx.TenantID)
			}
		}()

		writeCache := adapters.NewWriteOnlyAnalyticsCacheAdapter(bgCtx.CacheManager)
		if status.Action == "refresh_current" {
			return h.warmingService.WarmRecentHours(bgCtx, writeCache, status.MissingHours)
		}
		return h.warmingService.WarmHourlyEpinetData(bgCtx, writeCache, startHour)
	})
}

// HandleDashboardAnalytics handles GET /api/v1/analytics/dashboard
func (h *AnalyticsHandlers) HandleDashboardAnalytics(c *gin.Context) {
	tenantCtx, exists := middleware.GetTenantContext(c)
	if !exists {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "tenant context not found"})
		return
	}

	start := time.Now()
	h.logger.Analytics().Debug("Received dashboard analytics request", "method", c.Request.Method, "path", c.Request.URL.Path)

	startHour, endHour, err := parseTimeRange(c)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	_, epinetIDs, err := h.getEpinets(tenantCtx)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to get epinet IDs for analytics"})
		return
	}

	// With no epinets there is nothing to warm: ComputeDashboard returns the empty dashboard.
	refreshing := false
	if len(epinetIDs) > 0 {
		ready, stale := h.rangeReady(c, tenantCtx, epinetIDs, startHour, endHour, gin.H{"dashboard": gin.H{"status": "loading"}})
		if !ready {
			return
		}
		refreshing = stale
	}

	dashboard, err := h.dashboardAnalyticsService.ComputeDashboard(tenantCtx, startHour, endHour)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	h.logger.Analytics().Info("Dashboard analytics request completed", "startHour", startHour, "endHour", endHour, "duration", time.Since(start))
	h.logger.Perf().Info("Performance for HandleDashboardAnalytics request", "duration", time.Since(start), "tenantId", tenantCtx.TenantID, "success", true)

	respondAnalytics(c, gin.H{"dashboard": dashboard}, refreshing)
}

// HandleStoryfragmentAnalytics handles GET /api/v1/analytics/storyfragments
func (h *AnalyticsHandlers) HandleStoryfragmentAnalytics(c *gin.Context) {
	tenantCtx, exists := middleware.GetTenantContext(c)
	if !exists {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "tenant context not found"})
		return
	}

	start := time.Now()
	h.logger.Analytics().Debug("Received storyfragment analytics request", "method", c.Request.Method, "path", c.Request.URL.Path)

	startHour, endHour, err := parseTimeRange(c)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	_, epinetIDs, err := h.getEpinets(tenantCtx)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to get epinet IDs"})
		return
	}
	if len(epinetIDs) == 0 {
		c.JSON(http.StatusOK, gin.H{"storyfragments": []services.StoryfragmentAnalytics{}})
		return
	}

	ready, refreshing := h.rangeReady(c, tenantCtx, epinetIDs, startHour, endHour, gin.H{"storyfragments": gin.H{"status": "loading"}})
	if !ready {
		return
	}

	storyfragments, err := h.contentAnalyticsService.GetStoryfragmentAnalytics(tenantCtx, epinetIDs, startHour, endHour)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	h.logger.Analytics().Info("Storyfragment analytics request completed", "epinetCount", len(epinetIDs), "startHour", startHour, "endHour", endHour, "duration", time.Since(start))
	h.logger.Perf().Info("Performance for HandleStoryfragmentAnalytics request", "duration", time.Since(start), "tenantId", tenantCtx.TenantID, "success", true)

	respondAnalytics(c, gin.H{"storyfragments": storyfragments}, refreshing)
}

// HandleLeadMetrics handles GET /api/v1/analytics/leads
func (h *AnalyticsHandlers) HandleLeadMetrics(c *gin.Context) {
	tenantCtx, exists := middleware.GetTenantContext(c)
	if !exists {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "tenant context not found"})
		return
	}

	start := time.Now()
	h.logger.Analytics().Debug("Received lead analytics request", "method", c.Request.Method, "path", c.Request.URL.Path)

	startHour, endHour, err := parseTimeRange(c)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	_, epinetIDs, err := h.getEpinets(tenantCtx)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to get epinet IDs"})
		return
	}

	// Lead counts come from the database; with no epinets there is nothing to warm.
	refreshing := false
	if len(epinetIDs) > 0 {
		ready, stale := h.rangeReady(c, tenantCtx, epinetIDs, startHour, endHour, gin.H{"leads": gin.H{"status": "loading"}})
		if !ready {
			return
		}
		refreshing = stale
	}

	leadMetrics, err := h.leadAnalyticsService.ComputeLeadMetrics(tenantCtx, startHour, endHour)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	h.logger.Analytics().Info("Lead analytics request completed", "startHour", startHour, "endHour", endHour, "duration", time.Since(start))
	h.logger.Perf().Info("Performance for HandleLeadMetrics request", "duration", time.Since(start), "tenantId", tenantCtx.TenantID, "success", true)

	respondAnalytics(c, gin.H{"leads": leadMetrics}, refreshing)
}

// HandleAllAnalytics provides a composite analytics response.
func (h *AnalyticsHandlers) HandleAllAnalytics(c *gin.Context) {
	tenantCtx, exists := middleware.GetTenantContext(c)
	if !exists {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "tenant context not found"})
		return
	}

	start := time.Now()
	h.logger.Analytics().Debug("Received all analytics request", "method", c.Request.Method, "path", c.Request.URL.Path)

	startHour, endHour, err := parseTimeRange(c)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	epinets, epinetIDs, err := h.getEpinets(tenantCtx)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to get epinet IDs"})
		return
	}
	if len(epinetIDs) == 0 {
		h.respondAllAnalyticsWithoutEpinets(c, tenantCtx, startHour, endHour)
		return
	}
	epinetID := primaryEpinetID(epinets)
	filters := h.parseSankeyFilters(c, tenantCtx.TenantID, startHour, endHour)

	ready, refreshing := h.rangeReady(c, tenantCtx, epinetIDs, startHour, endHour, gin.H{
		"dashboard":          gin.H{"status": "loading"},
		"leads":              gin.H{"status": "loading"},
		"epinet":             gin.H{"status": "loading"},
		"userCounts":         []services.UserCount{},
		"hourlyNodeActivity": services.NewHourlyActivity(),
	})
	if !ready {
		return
	}

	var dashboard *services.DashboardAnalytics
	var leadMetrics *services.LeadMetrics
	var epinet *services.SankeyDiagram
	var userCounts []services.UserCount
	var hourlyNodeActivity *services.HourlyActivity
	var availableFilters []services.AvailableFilter
	var wg sync.WaitGroup
	errChan := make(chan error, 5)

	wg.Add(5)

	go func() {
		defer wg.Done()
		defer utilities.Recover("analytics dashboard", h.logger.Analytics(), func(v any) {
			errChan <- fmt.Errorf("panic in analytics dashboard: %v", v)
		})
		var err error
		dashboard, err = h.dashboardAnalyticsService.ComputeDashboard(tenantCtx, startHour, endHour)
		if err != nil {
			errChan <- fmt.Errorf("dashboard error: %w", err)
		}
	}()

	go func() {
		defer wg.Done()
		defer utilities.Recover("analytics lead metrics", h.logger.Analytics(), func(v any) {
			errChan <- fmt.Errorf("panic in analytics lead metrics: %v", v)
		})
		var err error
		leadMetrics, err = h.leadAnalyticsService.ComputeLeadMetrics(tenantCtx, startHour, endHour)
		if err != nil {
			errChan <- fmt.Errorf("lead metrics error: %w", err)
		}
	}()

	go func() {
		defer wg.Done()
		defer utilities.Recover("analytics epinet sankey", h.logger.Analytics(), func(v any) {
			errChan <- fmt.Errorf("panic in analytics epinet sankey: %v", v)
		})
		var err error
		epinet, availableFilters, err = h.epinetAnalyticsService.ComputeEpinetSankey(tenantCtx, epinetID, filters)
		if err != nil {
			errChan <- fmt.Errorf("epinet sankey error: %w", err)
		}
	}()

	go func() {
		defer wg.Done()
		defer utilities.Recover("analytics user counts", h.logger.Analytics(), func(v any) {
			errChan <- fmt.Errorf("panic in analytics user counts: %v", v)
		})
		var err error
		userCounts, err = h.analyticsService.GetFilteredVisitorCounts(tenantCtx, epinetID, filters.VisitorType, startHour, endHour)
		if err != nil {
			errChan <- fmt.Errorf("user counts error: %w", err)
		}
	}()

	go func() {
		defer wg.Done()
		defer utilities.Recover("analytics hourly activity", h.logger.Analytics(), func(v any) {
			errChan <- fmt.Errorf("panic in analytics hourly activity: %v", v)
		})
		var err error
		hourlyNodeActivity, err = h.contentAnalyticsService.GetHourlyNodeActivity(tenantCtx, epinetID, startHour, endHour)
		if err != nil {
			errChan <- fmt.Errorf("hourly activity error: %w", err)
		}
	}()

	wg.Wait()
	close(errChan)

	for err := range errChan {
		log.Printf("Error during parallel analytics computation: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to compute all analytics"})
		return
	}

	h.logger.Analytics().Info("All analytics request completed", "startHour", startHour, "endHour", endHour, "duration", time.Since(start))
	h.logger.Perf().Info("Performance for HandleAllAnalytics request", "duration", time.Since(start), "tenantId", tenantCtx.TenantID, "success", true)

	body := gin.H{
		"dashboard":          dashboard,
		"leads":              leadMetrics,
		"epinet":             epinet,
		"hourlyNodeActivity": hourlyNodeActivity,
		"availableFilters":   availableFilters,
	}
	setUserCounts(body, userCounts)
	respondAnalytics(c, body, refreshing)
}

// respondAllAnalyticsWithoutEpinets answers /analytics/all for a tenant with no
// epinets: the empty dashboard and journey, and the lead metrics, which come from
// the database and need no epinet. No warm is started.
func (h *AnalyticsHandlers) respondAllAnalyticsWithoutEpinets(c *gin.Context, tenantCtx *tenant.Context, startHour, endHour int) {
	dashboard, err := h.dashboardAnalyticsService.ComputeDashboard(tenantCtx, startHour, endHour)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	leadMetrics, err := h.leadAnalyticsService.ComputeLeadMetrics(tenantCtx, startHour, endHour)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"dashboard":          dashboard,
		"leads":              leadMetrics,
		"epinet":             &services.SankeyDiagram{Title: "User Journey Flow", Nodes: []services.SankeyNode{}, Links: []services.SankeyLink{}},
		"userCounts":         []services.UserCount{},
		"hourlyNodeActivity": services.NewHourlyActivity(),
		"availableFilters":   []services.AvailableFilter{},
	})
}

// HandleContentSummary processes requests for high-level content performance metrics.
func (h *AnalyticsHandlers) HandleContentSummary(c *gin.Context) {
	tenantCtx, exists := middleware.GetTenantContext(c)
	if !exists {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "tenant context not found"})
		return
	}

	start := time.Now()
	h.logger.Analytics().Debug("Received content summary request", "method", c.Request.Method, "path", c.Request.URL.Path)

	startHour, endHour, err := parseTimeRange(c)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	_, epinetIDs, err := h.getEpinets(tenantCtx)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to get epinet IDs"})
		return
	}

	// With no epinets there is nothing to warm: ComputeDashboard returns no hot content.
	refreshing := false
	if len(epinetIDs) > 0 {
		ready, stale := h.rangeReady(c, tenantCtx, epinetIDs, startHour, endHour, gin.H{"hotContent": nil, "status": "loading"})
		if !ready {
			return
		}
		refreshing = stale
	}

	dashboard, err := h.dashboardAnalyticsService.ComputeDashboard(tenantCtx, startHour, endHour)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	h.logger.Analytics().Info("Content summary request completed", "hotContentCount", len(dashboard.HotContent), "duration", time.Since(start))
	h.logger.Perf().Info("Performance for HandleContentSummary", "duration", time.Since(start), "tenantId", tenantCtx.TenantID, "success", true)

	respondAnalytics(c, gin.H{"hotContent": dashboard.HotContent}, refreshing)
}

// HandleLeadsDownload processes requests to export lead data as a downloadable file.
func (h *AnalyticsHandlers) HandleLeadsDownload(c *gin.Context) {
	tenantCtx, exists := middleware.GetTenantContext(c)
	if !exists {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "tenant context not found"})
		return
	}

	start := time.Now()

	csvData, err := h.leadAnalyticsService.GenerateLeadsCSV(tenantCtx)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	c.Header("Content-Type", "text/csv")
	c.Header("Content-Disposition", "attachment; filename=leads.csv")
	c.Data(http.StatusOK, "text/csv", csvData)

	h.logger.Analytics().Info("Leads download completed", "tenantId", tenantCtx.TenantID, "duration", time.Since(start))
}

// HandleLeadsList returns the rows of the leads export as JSON, for the on-screen list.
func (h *AnalyticsHandlers) HandleLeadsList(c *gin.Context) {
	tenantCtx, exists := middleware.GetTenantContext(c)
	if !exists {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "tenant context not found"})
		return
	}

	leads, err := h.leadAnalyticsService.ListLeads(tenantCtx)
	if err != nil {
		h.logger.Analytics().Error("Leads list failed", "tenantId", tenantCtx.TenantID, "error", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to list leads"})
		return
	}

	c.JSON(http.StatusOK, gin.H{"leads": leads})
}

// HandlePulse returns real-time activity metrics for the current tenant.
func (h *AnalyticsHandlers) HandlePulse(c *gin.Context) {
	tenantCtx, exists := middleware.GetTenantContext(c)
	if !exists {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "tenant context not found"})
		return
	}

	metrics, err := h.analyticsService.GetPulseMetrics(tenantCtx)
	if err != nil {
		h.logger.Analytics().Error("Failed to calculate pulse metrics", "error", err, "tenantId", tenantCtx.TenantID)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to calculate pulse metrics"})
		return
	}

	c.JSON(http.StatusOK, gin.H{"pulse": metrics})
}
