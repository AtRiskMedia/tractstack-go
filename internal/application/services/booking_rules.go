package services

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/domain/entities/content"
	saleEntity "github.com/AtRiskMedia/tractstack-go/internal/domain/entities/sale"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/caching/types"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
)

const (
	// busyCacheTTL is how long the owner's Google busy times are reused for a tenant.
	busyCacheTTL = 60 * time.Second
	// busyCacheDays is the cached window, from the start of today (UTC). The booking
	// calendar loads now to now + 30 days, so every calendar load falls inside it.
	busyCacheDays = 32
	// slotStep is the booking calendar's grid, counted from the business-hours start.
	slotStep = 15 * time.Minute
)

// busyWindow is one tenant's Google busy times for [from, to), read at fetchedAt.
type busyWindow struct {
	fetchedAt time.Time
	from      time.Time
	to        time.Time
	ranges    []TimeRange
}

// busyRanges returns the owner's Google busy times overlapping [start, end). A range
// inside today to busyCacheDays ahead is served from one cached read per tenant, kept
// busyCacheTTL; concurrent misses share one read. A range outside it is read directly.
// An error is returned and never cached.
func (s *BookingService) busyRanges(ctx context.Context, tenantCtx *tenant.Context, start, end time.Time) ([]TimeRange, error) {
	now := time.Now().UTC()
	from := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	to := from.AddDate(0, 0, busyCacheDays)
	if start.Before(from) || end.After(to) {
		return s.googleCalendarSvc.GetBusyRanges(ctx, tenantCtx, start, end)
	}

	tenantID := tenantCtx.TenantID
	if cached, ok := s.busyCache.Load(tenantID); ok {
		w := cached.(*busyWindow)
		if now.Sub(w.fetchedAt) < busyCacheTTL && !start.Before(w.from) && !end.After(w.to) {
			return rangesOverlapping(w.ranges, start, end), nil
		}
	}

	// The shared read is not cancelled with the first caller's request: other callers
	// wait on it. Each caller still stops waiting when its own request ends.
	shared := context.WithoutCancel(ctx)
	result := s.busyFetch.DoChan(tenantID, func() (any, error) {
		ranges, err := s.googleCalendarSvc.GetBusyRanges(shared, tenantCtx, from, to)
		if err != nil {
			return nil, err
		}
		w := &busyWindow{fetchedAt: time.Now().UTC(), from: from, to: to, ranges: ranges}
		s.busyCache.Store(tenantID, w)
		return w, nil
	})
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case r := <-result:
		if r.Err != nil {
			return nil, r.Err
		}
		return rangesOverlapping(r.Val.(*busyWindow).ranges, start, end), nil
	}
}

func rangesOverlapping(ranges []TimeRange, start, end time.Time) []TimeRange {
	out := make([]TimeRange, 0, len(ranges))
	for _, r := range ranges {
		if r.Start.Before(end) && r.End.After(start) {
			out = append(out, r)
		}
	}
	return out
}

// checkScheduleSlot checks [start, end) against the schedule as the booking calendar
// builds slots: the weekday (in the shop time zone) has business hours, the slot starts
// at the opening time plus a multiple of 15 minutes, and it ends by the closing time.
func checkScheduleSlot(scheduling types.Scheduling, start, end time.Time) error {
	tz := strings.TrimSpace(scheduling.Timezone)
	if tz == "" {
		tz = "UTC"
	}
	loc, err := time.LoadLocation(tz)
	if err != nil {
		return fmt.Errorf("failed to load the schedule time zone %q: %w", tz, err)
	}

	local := start.In(loc)
	hours, ok := scheduling.BusinessHours[strings.ToLower(local.Weekday().String())]
	if !ok {
		return bookingInputError("Appointments are not offered on that day.")
	}
	open, okOpen := wallTime(local, hours.Start, loc)
	closing, okClose := wallTime(local, hours.End, loc)
	if !okOpen || !okClose {
		return bookingInputError("Appointments are not offered on that day.")
	}
	if start.Before(open) || end.After(closing) {
		return bookingInputError("This time is outside business hours.")
	}
	if start.Sub(open)%slotStep != 0 {
		return bookingInputError("Appointments start on the quarter hour.")
	}
	return nil
}

// wallTime is the instant of the "HH:MM" clock time on day's date in loc.
func wallTime(day time.Time, clock string, loc *time.Location) (time.Time, bool) {
	t, err := time.Parse("15:04", strings.TrimSpace(clock))
	if err != nil {
		return time.Time{}, false
	}
	return time.Date(day.Year(), day.Month(), day.Day(), t.Hour(), t.Minute(), 0, 0, loc), true
}

// bookingNeedsPayment reports whether the booked resources can be confirmed only by a
// paid order: one of them has a Shopify gid (the checkout's own test), or one of the
// services is the serviceBound of a product, which is sold through that product.
func (s *BookingService) bookingNeedsPayment(tenantCtx *tenant.Context, resources []*content.ResourceNode) (bool, error) {
	serviceSlugs := map[string]bool{}
	for _, res := range resources {
		if res == nil {
			continue
		}
		if gid, _ := res.OptionsPayload["gid"].(string); gid != "" {
			return true, nil
		}
		if isBookingService(res) {
			serviceSlugs[res.Slug] = true
		}
	}
	if len(serviceSlugs) == 0 {
		return false, nil
	}

	products, err := s.resourceService.GetByFilters(tenantCtx, nil, []string{"product"}, nil)
	if err != nil {
		return false, fmt.Errorf("failed to load products for payment check: %w", err)
	}
	for _, product := range products {
		if bound, _ := product.OptionsPayload["serviceBound"].(string); bound != "" && serviceSlugs[strings.TrimSpace(bound)] {
			return true, nil
		}
	}
	return false, nil
}

// bookingOffered reports whether Shopify still offers every product behind the booked
// resources: a booked product itself, the product with a booked resource's gid, and any
// product whose serviceBound is a booked service. A product marked unavailable or
// deleted is not offered; a product without the mark is.
func (s *BookingService) bookingOffered(tenantCtx *tenant.Context, resources []*content.ResourceNode) (bool, error) {
	gids := map[string]bool{}
	serviceSlugs := map[string]bool{}
	for _, res := range resources {
		if res == nil {
			continue
		}
		if getResourceCategory(res) == "product" && !shopifyProductOffered(res) {
			return false, nil
		}
		if gid, _ := res.OptionsPayload["gid"].(string); gid != "" {
			gids[gid] = true
		}
		if isBookingService(res) {
			serviceSlugs[res.Slug] = true
		}
	}
	if len(gids) == 0 && len(serviceSlugs) == 0 {
		return true, nil
	}

	products, err := s.resourceService.GetByFilters(tenantCtx, nil, []string{"product"}, nil)
	if err != nil {
		return false, fmt.Errorf("failed to load products for the availability check: %w", err)
	}
	for _, product := range products {
		gid, _ := product.OptionsPayload["gid"].(string)
		bound, _ := product.OptionsPayload["serviceBound"].(string)
		linked := (gid != "" && gids[gid]) || (bound != "" && serviceSlugs[strings.TrimSpace(bound)])
		if linked && !shopifyProductOffered(product) {
			return false, nil
		}
	}
	return true, nil
}

// shopifyProductOffered is false for a product the sync marked unavailable or deleted.
func shopifyProductOffered(product *content.ResourceNode) bool {
	status, _ := product.OptionsPayload[shopifyStatusField].(string)
	return status != shopifyStatusUnavailable && status != shopifyStatusDeleted
}

// bookingPaidBy reports whether a paid order's lines cover the booked resources, the
// paid rule bookingNeedsPayment applies, line by line: a resource with a Shopify gid (a
// service or a product) is covered by a line mapped to a product with the same gid; a
// service a product names in serviceBound is covered by a line mapped to that product;
// any other resource is free. A booked id that no longer exists is not covered.
// Quantities are not compared: a shared fee is one line for several services.
func (s *BookingService) bookingPaidBy(tenantCtx *tenant.Context, resourceIDs []string, products []*content.ResourceNode, lines []saleEntity.SaleProductLine) (bool, error) {
	if len(resourceIDs) == 0 {
		return true, nil
	}
	resources, err := s.resourceService.GetByIDs(tenantCtx, resourceIDs)
	if err != nil {
		return false, fmt.Errorf("failed to load booked resources for the paid check: %w", err)
	}
	byID := resourceNodesByID(resources)

	paidGIDs := map[string]bool{}
	paidProducts := map[string]bool{}
	for _, line := range lines {
		if line.ResourceID == "" {
			continue
		}
		paidProducts[line.ResourceID] = true
		if line.GID != "" {
			paidGIDs[line.GID] = true
		}
	}

	for _, id := range resourceIDs {
		res := byID[id]
		if res == nil {
			return false, nil
		}
		if gid, _ := res.OptionsPayload["gid"].(string); gid != "" {
			if !paidGIDs[gid] {
				return false, nil
			}
			continue
		}
		if !isBookingService(res) {
			continue
		}
		bound, covered := false, false
		for _, product := range products {
			if product == nil {
				continue
			}
			if name, _ := product.OptionsPayload["serviceBound"].(string); strings.TrimSpace(name) == res.Slug && name != "" {
				bound = true
				if paidProducts[product.ID] {
					covered = true
				}
			}
		}
		if bound && !covered {
			return false, nil
		}
	}
	return true, nil
}
