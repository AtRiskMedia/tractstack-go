// Package handlers provides HTTP handlers for the presentation layer.
package handlers

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/application/services"
	"github.com/AtRiskMedia/tractstack-go/internal/domain/entities/booking"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/caching/types"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/observability/logging"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/security"
	"github.com/AtRiskMedia/tractstack-go/internal/presentation/http/middleware"
	"github.com/gin-gonic/gin"
)

// ConfirmBookingRequest defines the payload for manually confirming a free booking hold.
type ConfirmBookingRequest struct {
	TraceID    string `json:"traceId" binding:"required"`
	HoldSecret string `json:"holdSecret"`
}

// ReleaseHoldRequest is the body of DELETE /bookings/hold/:traceId: the hold's secret.
type ReleaseHoldRequest struct {
	HoldSecret string `json:"holdSecret"`
}

// HoldSlotRequest defines the payload for creating a temporary booking hold. The end of
// the slot is the server's, from the booked services, so a client end time is not read.
type HoldSlotRequest struct {
	TraceID         string    `json:"traceId" binding:"required"`
	ResourceIDs     []string  `json:"resourceIds" binding:"required"`
	LeadID          string    `json:"leadId" binding:"required"`
	StartTime       time.Time `json:"startTime" binding:"required"`
	AppointmentMode string    `json:"appointmentMode" binding:"required"`
}

// busyInterval is one busy time in the public availability: a booking or the owner's
// Google busy time, with nothing about who booked it.
type busyInterval struct {
	StartTime time.Time `json:"startTime"`
	EndTime   time.Time `json:"endTime"`
}

// availabilityResponse is the public availability: the busy intervals and the schedule
// the calendar builds slots from, with businessHours and unavailableHours never null.
func availabilityResponse(ranges []services.TimeRange, scheduling types.Scheduling) gin.H {
	bookings := make([]busyInterval, 0, len(ranges))
	for _, r := range ranges {
		bookings = append(bookings, busyInterval{StartTime: r.Start, EndTime: r.End})
	}
	if scheduling.BusinessHours == nil {
		scheduling.BusinessHours = map[string]types.TimeBlock{}
	}
	if scheduling.UnavailableHours == nil {
		scheduling.UnavailableHours = []types.TimeBlock{}
	}
	return gin.H{
		"bookings":   bookings,
		"scheduling": scheduling,
	}
}

// BookingHandlers provides endpoints for the native booking engine.
type BookingHandlers struct {
	bookingService *services.BookingService
	logger         *logging.ChanneledLogger
}

// NewBookingHandlers creates a new instance of BookingHandlers.
func NewBookingHandlers(
	bookingService *services.BookingService,
	logger *logging.ChanneledLogger,
) *BookingHandlers {
	return &BookingHandlers{
		bookingService: bookingService,
		logger:         logger,
	}
}

// HandleGetAvailability returns a list of existing bookings to allow the frontend to calculate open slots.
func (h *BookingHandlers) HandleGetAvailability(c *gin.Context) {
	tenantCtx, exists := middleware.GetTenantContext(c)
	if !exists {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "tenant context not found"})
		return
	}

	startStr := c.Query("start")
	endStr := c.Query("end")

	start, err := time.Parse(time.RFC3339, startStr)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid start time format"})
		return
	}

	end, err := time.Parse(time.RFC3339, endStr)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid end time format"})
		return
	}
	if !end.After(start) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "end time must be after start time"})
		return
	}

	ranges, err := h.bookingService.GetAvailability(c.Request.Context(), tenantCtx, start, end)
	if err != nil {
		h.logger.System().Error("Failed to fetch availability", "error", err, "tenantId", tenantCtx.TenantID)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to fetch availability"})
		return
	}

	// The schedule is the calendar's source for business hours and the time zone.
	c.JSON(http.StatusOK, availabilityResponse(ranges, tenantCtx.Config.BrandConfig.Scheduling))
}

// HandleHoldSlot attempts to create a PENDING booking hold for a specific time slot.
func (h *BookingHandlers) HandleHoldSlot(c *gin.Context) {
	tenantCtx, exists := middleware.GetTenantContext(c)
	if !exists {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "tenant context not found"})
		return
	}

	// A hold is made for a lead only by that lead: the profile token must prove the
	// body's leadId.
	bearer := strings.TrimSpace(c.GetHeader("Authorization"))
	if !strings.HasPrefix(bearer, "Bearer ") {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "profile token required"})
		return
	}
	tokenLeadID, err := security.LeadIDFromProfileToken(strings.TrimSpace(strings.TrimPrefix(bearer, "Bearer ")), tenantCtx.Config.JWTSecret)
	if err != nil {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "profile token required"})
		return
	}

	var req HoldSlotRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": fmt.Sprintf("invalid request body: %v", err)})
		return
	}
	if req.LeadID != tokenLeadID {
		c.JSON(http.StatusForbidden, gin.H{"error": "profile token does not match the lead"})
		return
	}

	held, err := h.bookingService.HoldSlot(
		c.Request.Context(),
		tenantCtx,
		req.TraceID,
		req.ResourceIDs,
		req.LeadID,
		req.StartTime.UTC(),
		req.AppointmentMode,
	)
	if err != nil {
		var inputErr *services.BookingInputError
		switch {
		case errors.As(err, &inputErr):
			c.JSON(http.StatusBadRequest, gin.H{"error": inputErr.Message})
		case errors.Is(err, services.ErrSlotUnavailable):
			c.JSON(http.StatusConflict, gin.H{"error": "This time is no longer available."})
		case errors.Is(err, services.ErrServiceUnavailable):
			c.JSON(http.StatusConflict, gin.H{"error": "This service is not available right now."})
		default:
			h.logger.System().Error("Failed to hold booking slot", "error", err, "traceId", req.TraceID, "tenantId", tenantCtx.TenantID)
			c.JSON(http.StatusInternalServerError, gin.H{"error": "The time could not be held. Please try again."})
		}
		return
	}

	h.logger.System().Info("Booking hold created", "traceId", req.TraceID, "tenantId", tenantCtx.TenantID)
	c.JSON(http.StatusCreated, gin.H{
		"success":    true,
		"status":     "PENDING",
		"holdSecret": held.HoldSecret,
		"startTime":  held.StartTime,
		"endTime":    held.EndTime,
	})
}

// HandleReleaseHold drops a pending booking when explicitly cancelled by the frontend
func (h *BookingHandlers) HandleReleaseHold(c *gin.Context) {
	tenantCtx, exists := middleware.GetTenantContext(c)
	if !exists {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "tenant context not found"})
		return
	}

	traceID := c.Param("traceId")
	if !booking.ValidTraceID(traceID) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid traceId"})
		return
	}

	// A missing body is a missing secret, refused like a wrong one.
	var req ReleaseHoldRequest
	_ = c.ShouldBindJSON(&req)

	if err := h.bookingService.ReleaseHold(tenantCtx, traceID, req.HoldSecret); err != nil {
		if errors.Is(err, services.ErrHoldInCheckout) {
			c.JSON(http.StatusConflict, gin.H{"error": "hold is in checkout"})
			return
		}
		if errors.Is(err, services.ErrHoldSecretMismatch) {
			c.JSON(http.StatusForbidden, gin.H{"error": "hold secret does not match"})
			return
		}
		h.logger.System().Error("Failed to release hold", "error", err, "traceId", traceID)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to release hold"})
		return
	}

	c.Status(http.StatusOK)
}

// HandleConfirmBooking manually transitions a pending hold to confirmed.
// This endpoint is explicitly used for free carts that bypass the Shopify checkout webhook flow.
func (h *BookingHandlers) HandleConfirmBooking(c *gin.Context) {
	tenantCtx, exists := middleware.GetTenantContext(c)
	if !exists {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "tenant context not found"})
		return
	}

	var req ConfirmBookingRequest
	if err := c.ShouldBindJSON(&req); err != nil || !booking.ValidTraceID(req.TraceID) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid request body"})
		return
	}

	// This route confirms only bookings that need no payment; a paid one is confirmed
	// by its Shopify order.
	if err := h.bookingService.ConfirmFreeBooking(tenantCtx, req.TraceID, req.HoldSecret); err != nil {
		switch {
		case errors.Is(err, services.ErrBookingNotFound):
			c.JSON(http.StatusNotFound, gin.H{"error": "This booking has expired. Please choose a time again."})
		case errors.Is(err, services.ErrBookingNotPending):
			c.JSON(http.StatusConflict, gin.H{"error": "This booking is already confirmed or cancelled."})
		case errors.Is(err, services.ErrHoldSecretMismatch):
			c.JSON(http.StatusForbidden, gin.H{"error": "This booking could not be confirmed. Please choose a time again."})
		case errors.Is(err, services.ErrPaymentRequired):
			c.JSON(http.StatusForbidden, gin.H{"error": "This booking needs payment."})
		default:
			h.logger.System().Error("Failed to confirm free booking", "error", err, "traceId", req.TraceID, "tenantId", tenantCtx.TenantID)
			c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to confirm booking"})
		}
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"status":  "CONFIRMED",
	})
}

// HandleListBookings returns a paginated list of bookings for the administrative dashboard.
func (h *BookingHandlers) HandleListBookings(c *gin.Context) {
	tenantCtx, exists := middleware.GetTenantContext(c)
	if !exists {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "tenant context not found"})
		return
	}

	limit, offset := listPage(c)

	status := c.DefaultQuery("status", "ALL")

	bookings, totalCount, err := h.bookingService.ListBookings(tenantCtx, limit, offset, status)
	if err != nil {
		h.logger.System().Error("Failed to list bookings", "error", err, "tenantId", tenantCtx.TenantID)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to list bookings"})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"data":       bookings,
		"totalCount": totalCount,
	})
}

// HandleGetMetrics retrieves aggregated booking volume and conversion statistics.
func (h *BookingHandlers) HandleGetMetrics(c *gin.Context) {
	tenantCtx, exists := middleware.GetTenantContext(c)
	if !exists {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "tenant context not found"})
		return
	}

	metrics, err := h.bookingService.GetMetrics(tenantCtx)
	if err != nil {
		h.logger.System().Error("Failed to get booking metrics", "error", err, "tenantId", tenantCtx.TenantID)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to get booking metrics"})
		return
	}

	c.JSON(http.StatusOK, metrics)
}

// HandleCancelBooking manually cancels an existing booking from the administrative dashboard.
func (h *BookingHandlers) HandleCancelBooking(c *gin.Context) {
	tenantCtx, exists := middleware.GetTenantContext(c)
	if !exists {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "tenant context not found"})
		return
	}

	traceID := c.Param("traceId")
	if !booking.ValidTraceID(traceID) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid traceId"})
		return
	}

	if err := h.bookingService.CancelBooking(tenantCtx, traceID); err != nil {
		h.logger.System().Error("Failed to cancel booking", "error", err, "traceId", traceID, "tenantId", tenantCtx.TenantID)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to cancel booking"})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"status":  "CANCELLED",
	})
}
