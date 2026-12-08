// Package services provides business logic and orchestration for the application.
package services

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/domain/entities/booking"
	"github.com/AtRiskMedia/tractstack-go/internal/domain/entities/content"
	"github.com/AtRiskMedia/tractstack-go/internal/domain/entities/emailoutbox"
	saleEntity "github.com/AtRiskMedia/tractstack-go/internal/domain/entities/sale"
	"github.com/AtRiskMedia/tractstack-go/internal/domain/user"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/observability/logging"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/utilities"
	"github.com/AtRiskMedia/tractstack-go/pkg/config"
	"golang.org/x/sync/singleflight"
)

var (
	// ErrBookingNotFound means no booking has the trace id.
	ErrBookingNotFound = errors.New("booking not found for trace ID")
	// ErrBookingNotConfirmable means a paid order cannot confirm its booking: the booking
	// is cancelled, or confirmed by another order.
	ErrBookingNotConfirmable = errors.New("booking cannot be confirmed by this order")
	// ErrHoldInCheckout means the hold was handed to Shopify checkout: the buyer can no
	// longer release it; the paid order confirms it, or the expiry sweep removes it.
	ErrHoldInCheckout = errors.New("booking hold is in checkout")
	// ErrHoldExpired means a pending hold is past its hold timeout and can no longer go
	// to checkout.
	ErrHoldExpired = errors.New("booking hold has expired")
	// ErrBookingNotPending means the booking is no longer a hold: confirmed or cancelled.
	ErrBookingNotPending = errors.New("booking is not pending")
	// ErrPaymentRequired means the booking can be confirmed only by a paid order.
	ErrPaymentRequired = errors.New("booking requires payment")
	// ErrHoldSecretMismatch means the hold secret is missing or not the hold's.
	ErrHoldSecretMismatch = errors.New("hold secret does not match")
	// ErrSlotUnavailable means the time, with the buffer gap after it, is taken.
	ErrSlotUnavailable = errors.New("time slot is not available")
	// ErrServiceUnavailable means a booked item's Shopify product is unavailable or deleted.
	ErrServiceUnavailable = errors.New("service is not available")
)

// BookingInputError is a hold request the schedule or the catalogue does not allow.
// Its message is shown to the visitor.
type BookingInputError struct {
	Message string
}

func (e *BookingInputError) Error() string { return e.Message }

func bookingInputError(message string) error { return &BookingInputError{Message: message} }

// HoldResult is the slot a hold took, with the end the server computed, and the hold's
// secret: returned once, it is what release and free confirm require.
type HoldResult struct {
	StartTime  time.Time
	EndTime    time.Time
	HoldSecret string
}

// newHoldSecret returns a random hold secret (32 bytes, base64url) and the hash stored
// for it.
func newHoldSecret() (string, string, error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", "", fmt.Errorf("failed to create hold secret: %w", err)
	}
	secret := base64.RawURLEncoding.EncodeToString(raw)
	return secret, hashHoldSecret(secret), nil
}

func hashHoldSecret(secret string) string {
	sum := sha256.Sum256([]byte(secret))
	return hex.EncodeToString(sum[:])
}

// checkHoldSecret compares secret with the hold's stored hash in constant time. A hold
// with no stored secret (made before holds had secrets) matches nothing.
func checkHoldSecret(tenantCtx *tenant.Context, traceID, secret string) error {
	stored, found, err := tenantCtx.BookingRepo().FindHoldSecretHash(tenantCtx.TenantID, traceID)
	if err != nil {
		return err
	}
	if !found || secret == "" || subtle.ConstantTimeCompare([]byte(stored), []byte(hashHoldSecret(secret))) != 1 {
		return ErrHoldSecretMismatch
	}
	return nil
}

const remoteConfirmationEmailMaxWait = 60 * time.Second

// BookingService handles business logic and orchestration for reservations.
type BookingService struct {
	logger            *logging.ChanneledLogger
	resourceService   *ResourceService
	emailWorker       *EmailWorker
	googleCalendarSvc *GoogleCalendarService
	locks             sync.Map // Maps tenantID string to *sync.Mutex for WAL-mode queueing
	busyCache         sync.Map // Maps tenantID string to *busyWindow
	busyFetch         singleflight.Group
}

// NewBookingService creates a new booking service instance.
func NewBookingService(
	logger *logging.ChanneledLogger,
	resourceService *ResourceService,
	emailWorker *EmailWorker,
	googleCalendarSvc *GoogleCalendarService,
) *BookingService {
	return &BookingService{
		logger:            logger,
		resourceService:   resourceService,
		emailWorker:       emailWorker,
		googleCalendarSvc: googleCalendarSvc,
	}
}

// getTenantLock retrieves or creates a mutex for the specific tenant to prevent SQLite WAL-mode concurrency crashes.
func (s *BookingService) getTenantLock(tenantID string) *sync.Mutex {
	lock, _ := s.locks.LoadOrStore(tenantID, &sync.Mutex{})
	return lock.(*sync.Mutex)
}

func (s *BookingService) sendRemoteBookingConfirmationOnce(tenantCtx *tenant.Context, traceID string) {
	mu := s.getTenantLock(tenantCtx.TenantID)
	mu.Lock()
	defer mu.Unlock()

	if s.emailWorker == nil {
		return
	}

	repo := tenantCtx.BookingRepo()
	b, err := repo.FindByID(tenantCtx.TenantID, traceID)
	if err != nil || b == nil {
		return
	}
	if b.Status != booking.StatusConfirmed {
		return
	}
	if b.AppointmentMode != booking.AppointmentModeRemote {
		return
	}
	if b.ConfirmationEmailSent {
		return
	}

	lead, err := tenantCtx.LeadRepo().FindByID(b.LeadID)
	if err != nil || lead == nil || strings.TrimSpace(lead.Email) == "" {
		return
	}

	data := s.buildBookingEmailData(tenantCtx, b, lead.FirstName, b.ShopifyOrderID, nil)
	queued, err := repo.QueueConfirmation(tenantCtx.TenantID, traceID, s.emailWorker.Message(EmailJob{
		To:           []string{lead.Email},
		Category:     "bookings",
		TemplateName: "booking-remote-confirmed",
		Data:         data,
	}))
	if err != nil {
		s.logger.System().Error("Failed to queue remote booking confirmation", "tenantId", tenantCtx.TenantID, "traceId", traceID, "error", err)
		return
	}
	if queued {
		s.emailWorker.Wake(tenantCtx.TenantID)
	}
}

// SendUnsentRemoteConfirmations sends the remote confirmations whose deferred send was
// lost (a restart during the wait, or a Google sync that never finished). It is run by
// BookingReconciliationWorker; each booking is re-checked under the tenant lock.
func (s *BookingService) SendUnsentRemoteConfirmations(tenantCtx *tenant.Context, now time.Time) (int, error) {
	traceIDs, err := tenantCtx.BookingRepo().FindUnsentRemoteConfirmations(tenantCtx.TenantID, now, googleSyncLostBefore(now))
	if err != nil {
		return 0, fmt.Errorf("failed to find unsent remote confirmations: %w", err)
	}
	for _, traceID := range traceIDs {
		s.sendRemoteBookingConfirmationOnce(tenantCtx, traceID)
	}
	return len(traceIDs), nil
}

// GetAvailability returns the busy intervals in a time window: the site's own bookings
// that are not cancelled and the owner's busy times from Google Calendar. Without the
// busy times there is no answer: a slot the owner is busy in must not be offered.
func (s *BookingService) GetAvailability(ctx context.Context, tenantCtx *tenant.Context, start, end time.Time) ([]TimeRange, error) {
	existingBookings, err := tenantCtx.BookingRepo().FindOverlapping(tenantCtx.TenantID, start, end)
	if err != nil {
		return nil, fmt.Errorf("failed to fetch overlapping bookings: %w", err)
	}

	busyRanges, err := s.busyRanges(ctx, tenantCtx, start, end)
	if err != nil {
		return nil, fmt.Errorf("failed to load Google busy ranges: %w", err)
	}

	out := make([]TimeRange, 0, len(existingBookings)+len(busyRanges))
	for _, b := range existingBookings {
		out = append(out, TimeRange{Start: b.StartTime.UTC(), End: b.EndTime.UTC()})
	}
	for _, busy := range busyRanges {
		out = append(out, TimeRange{Start: busy.Start.UTC(), End: busy.End.UTC()})
	}
	return out, nil
}

// lostHoldRetries is when removeLostHold tries: at once, and again while the database may
// still not answer. After that the hold ends with BookingHoldTimeout, as an abandoned one.
// A variable only for tests.
var lostHoldRetries = []time.Duration{0, 5 * time.Second, 30 * time.Second, 2 * time.Minute}

// removeLostHold removes, in the background, a hold that may have been stored although its
// store failed. The secret makes sure it is that hold and no other.
func (s *BookingService) removeLostHold(tenantCtx *tenant.Context, traceID, secretHash string) {
	utilities.Go("remove lost hold "+traceID, s.logger.System(), func() {
		var err error
		for _, wait := range lostHoldRetries {
			time.Sleep(wait)
			if err = tenantCtx.BookingRepo().DeleteHold(tenantCtx.TenantID, traceID, secretHash); err == nil {
				return
			}
		}
		s.logger.System().Warn("A booking hold that may have been stored could not be removed; it expires by itself", "tenantId", tenantCtx.TenantID, "traceId", traceID, "error", err)
	})
}

// HoldSlot holds a time slot for a lead as a PENDING booking. The slot must fit the
// schedule as the booking calendar builds it (the weekday's business hours in the shop
// time zone, on the 15-minute grid from opening), and the slot plus the buffer gap after
// it must not overlap a booking, an unavailable block or the owner's Google busy time.
// The length is the server's, from the booked services; the client's end is not used.
func (s *BookingService) HoldSlot(ctx context.Context, tenantCtx *tenant.Context, traceID string, resourceIDs []string, leadID string, start time.Time, appointmentModeRaw string) (*HoldResult, error) {
	if !booking.ValidTraceID(traceID) {
		return nil, bookingInputError("Invalid booking reference.")
	}
	if start.Before(time.Now()) {
		return nil, bookingInputError("This time has already passed.")
	}

	resources, err := s.holdResources(tenantCtx, resourceIDs)
	if err != nil {
		return nil, err
	}
	offered, err := s.bookingOffered(tenantCtx, resources)
	if err != nil {
		return nil, err
	}
	if !offered {
		return nil, ErrServiceUnavailable
	}

	var rawMinutes float64
	for _, res := range resources {
		if val, ok := res.OptionsPayload["bookingLengthMinutes"]; ok {
			// JSON unmarshaler converts numbers to float64 for any/interface{} types
			if minutes, ok := val.(float64); ok {
				rawMinutes += minutes
			}
		}
	}

	// Snap to 15-minute intervals matching the frontend's scheduling grid
	interval := 15.0
	snappedMinutes := math.Ceil(rawMinutes/interval) * interval

	// Max Duration 0 means no limit; a value above 0 caps the length.
	scheduling := tenantCtx.Config.BrandConfig.Scheduling
	maxLength := float64(scheduling.MaxLengthMinutes)
	if maxLength > 0 && snappedMinutes > maxLength {
		snappedMinutes = maxLength
	}

	// A service with no length takes one 15-minute step.
	if snappedMinutes == 0 {
		snappedMinutes = interval
	}

	end := start.Add(time.Duration(snappedMinutes) * time.Minute)
	if err := checkScheduleSlot(scheduling, start, end); err != nil {
		return nil, err
	}
	blockUntil := end.Add(time.Duration(scheduling.BufferGapsMinutes) * time.Minute)

	for _, block := range scheduling.UnavailableHours {
		blockStart, err1 := time.Parse(time.RFC3339, block.Start)
		blockEnd, err2 := time.Parse(time.RFC3339, block.End)
		if err1 == nil && err2 == nil && start.Before(blockEnd) && blockUntil.After(blockStart) {
			return nil, ErrSlotUnavailable
		}
	}

	serviceResources, err := s.resolveBookingServiceResources(tenantCtx, resources)
	if err != nil {
		return nil, fmt.Errorf("failed to resolve booking service resources: %w", err)
	}

	appointmentMode := booking.AppointmentMode(strings.ToUpper(strings.TrimSpace(appointmentModeRaw)))
	if appointmentMode != booking.AppointmentModeRemote {
		appointmentMode = booking.AppointmentModeInPerson
	}
	appointmentMode, err = s.resolveAppointmentMode(tenantCtx, appointmentMode, serviceResources)
	if err != nil {
		return nil, err
	}

	busy, err := s.busyRanges(ctx, tenantCtx, start, blockUntil)
	if err != nil {
		return nil, fmt.Errorf("failed to load Google busy ranges: %w", err)
	}
	for _, r := range busy {
		if start.Before(r.End) && blockUntil.After(r.Start) {
			return nil, ErrSlotUnavailable
		}
	}

	mu := s.getTenantLock(tenantCtx.TenantID)
	mu.Lock()
	defer mu.Unlock()

	// Check if client disconnected/timed out while waiting for the WAL queue
	if ctx.Err() != nil {
		return nil, fmt.Errorf("client aborted request before lock acquisition: %w", ctx.Err())
	}

	repo := tenantCtx.BookingRepo()
	overlapping, err := repo.FindOverlapping(tenantCtx.TenantID, start, blockUntil)
	if err != nil {
		return nil, fmt.Errorf("failed to check availability: %w", err)
	}
	if len(overlapping) > 0 {
		return nil, ErrSlotUnavailable
	}

	newBooking := &booking.Booking{
		ID:                    traceID,
		ResourceIDs:           resourceIDs,
		LeadID:                leadID,
		StartTime:             start,
		EndTime:               end,
		Status:                booking.StatusPending,
		AppointmentMode:       appointmentMode,
		GoogleSyncStatus:      booking.GoogleSyncNotSynced,
		ConfirmationEmailSent: false,
		LinkAddedEmailSent:    false,
		CreatedAt:             time.Now().UTC(),
	}

	secret, secretHash, err := newHoldSecret()
	if err != nil {
		return nil, err
	}
	// The guarded insert also covers another process writing the same database.
	stored, err := repo.StoreHold(tenantCtx.TenantID, newBooking, blockUntil, secretHash)
	if err != nil {
		// It may have landed. Without its secret nobody could use it, and it would keep
		// this visitor, too, from the time.
		s.removeLostHold(tenantCtx, traceID, secretHash)
		return nil, fmt.Errorf("failed to store booking hold: %w", err)
	}
	if !stored {
		return nil, ErrSlotUnavailable
	}

	s.logger.System().Info("Booking slot held successfully",
		"traceId", traceID,
		"tenantId", tenantCtx.TenantID,
		"durationMinutes", snappedMinutes)

	return &HoldResult{StartTime: start, EndTime: end, HoldSecret: secret}, nil
}

// holdResources loads the hold's resources: the list must not be empty, every id must
// exist, and at least one must be a service (category service or a booking length).
func (s *BookingService) holdResources(tenantCtx *tenant.Context, resourceIDs []string) ([]*content.ResourceNode, error) {
	if len(resourceIDs) == 0 {
		return nil, bookingInputError("Choose a service to book.")
	}
	unique := make([]string, 0, len(resourceIDs))
	seen := make(map[string]bool, len(resourceIDs))
	for _, id := range resourceIDs {
		if !seen[id] {
			seen[id] = true
			unique = append(unique, id)
		}
	}
	resources, err := s.resourceService.GetByIDs(tenantCtx, unique)
	if err != nil {
		return nil, fmt.Errorf("failed to load booked resources: %w", err)
	}
	if len(resources) != len(unique) {
		return nil, bookingInputError("A booked item no longer exists.")
	}
	for _, res := range resources {
		if isBookingService(res) {
			return resources, nil
		}
	}
	return nil, bookingInputError("Choose a service to book.")
}

func isBookingService(res *content.ResourceNode) bool {
	return res != nil && ((res.CategorySlug != nil && *res.CategorySlug == "service") || hasBookingLength(res.OptionsPayload))
}

func (s *BookingService) resolveBookingServiceResources(tenantCtx *tenant.Context, resources []*content.ResourceNode) ([]*content.ResourceNode, error) {
	serviceMap := map[string]*content.ResourceNode{}

	for _, resource := range resources {
		if resource == nil {
			continue
		}

		if isBookingService(resource) {
			serviceMap[resource.ID] = resource
		}

		if boundSlug, ok := resource.OptionsPayload["serviceBound"].(string); ok && strings.TrimSpace(boundSlug) != "" {
			boundService, err := s.resourceService.GetBySlug(tenantCtx, boundSlug)
			if err != nil {
				return nil, fmt.Errorf("failed to resolve serviceBound resource %q: %w", boundSlug, err)
			}
			if boundService != nil {
				serviceMap[boundService.ID] = boundService
			}
		}
	}

	out := make([]*content.ResourceNode, 0, len(serviceMap))
	for _, service := range serviceMap {
		out = append(out, service)
	}
	return out, nil
}

func (s *BookingService) resolveAppointmentMode(
	tenantCtx *tenant.Context,
	requestedMode booking.AppointmentMode,
	serviceResources []*content.ResourceNode,
) (booking.AppointmentMode, error) {
	scheduling := tenantCtx.Config.BrandConfig.Scheduling
	if scheduling.RemoteOnly {
		return booking.AppointmentModeRemote, nil
	}

	if requestedMode == booking.AppointmentModeRemote && !scheduling.AllowRemote {
		return "", bookingInputError("Remote appointments are not offered.")
	}

	finalMode := requestedMode
	if finalMode != booking.AppointmentModeRemote {
		finalMode = booking.AppointmentModeInPerson
	}

	for _, resource := range serviceResources {
		allowRemote, remoteOnly := serviceRemoteFlags(resource.OptionsPayload)
		if remoteOnly {
			allowRemote = true
			finalMode = booking.AppointmentModeRemote
		}

		if finalMode == booking.AppointmentModeRemote && !allowRemote {
			return "", bookingInputError(fmt.Sprintf("%s is not offered as a remote appointment.", resource.Title))
		}
	}

	return finalMode, nil
}

func hasBookingLength(payload map[string]interface{}) bool {
	_, ok := payload["bookingLengthMinutes"]
	return ok
}

func serviceRemoteFlags(payload map[string]interface{}) (allowRemote bool, remoteOnly bool) {
	allowRemote = parseBoolPayload(payload["allowRemote"])
	remoteOnly = parseBoolPayload(payload["remoteOnly"])
	if remoteOnly {
		allowRemote = true
	}
	return
}

func parseBoolPayload(value interface{}) bool {
	switch typed := value.(type) {
	case bool:
		return typed
	case string:
		return strings.EqualFold(strings.TrimSpace(typed), "true")
	default:
		return false
	}
}

// ConfirmFreeBooking confirms a hold that needs no payment, for POST /bookings/confirm.
// The booking must exist (ErrBookingNotFound) and be PENDING (ErrBookingNotPending),
// the caller must hold its secret (ErrHoldSecretMismatch), and its services must be
// free (ErrPaymentRequired).
func (s *BookingService) ConfirmFreeBooking(tenantCtx *tenant.Context, traceID, holdSecret string) error {
	mu := s.getTenantLock(tenantCtx.TenantID)
	mu.Lock()
	defer mu.Unlock()

	b, err := tenantCtx.BookingRepo().FindByID(tenantCtx.TenantID, traceID)
	if err != nil {
		return fmt.Errorf("failed to retrieve booking for confirmation: %w", err)
	}
	if b == nil {
		return ErrBookingNotFound
	}
	if b.Status != booking.StatusPending {
		return ErrBookingNotPending
	}
	if err := checkHoldSecret(tenantCtx, traceID, holdSecret); err != nil {
		return err
	}

	resources, err := s.resourceService.GetByIDs(tenantCtx, b.ResourceIDs)
	if err != nil {
		return fmt.Errorf("failed to retrieve resources for validation: %w", err)
	}
	paid, err := s.bookingNeedsPayment(tenantCtx, resources)
	if err != nil {
		return err
	}
	if paid {
		return ErrPaymentRequired
	}

	return s.confirmPending(tenantCtx, b, nil, resources)
}

// ConfirmPaidBooking confirms a hold, pending or in checkout, paid by the Shopify order
// shopifyOrderID (orders/paid). A booking already confirmed by the same order is left as it is (a
// redelivered webhook) and gives nil; one cancelled, or confirmed by another order,
// gives ErrBookingNotConfirmable, which the paid path records and reports to the admin
// rather than retrying.
func (s *BookingService) ConfirmPaidBooking(tenantCtx *tenant.Context, traceID string, shopifyOrderID string) error {
	mu := s.getTenantLock(tenantCtx.TenantID)
	mu.Lock()
	defer mu.Unlock()

	b, err := tenantCtx.BookingRepo().FindByID(tenantCtx.TenantID, traceID)
	if err != nil {
		return fmt.Errorf("failed to retrieve booking for confirmation: %w", err)
	}
	if b == nil {
		return ErrBookingNotFound
	}
	if b.Status == booking.StatusConfirmed && b.ShopifyOrderID != nil && *b.ShopifyOrderID == shopifyOrderID {
		return nil
	}
	if b.Status != booking.StatusPending && b.Status != booking.StatusInCheckout {
		return ErrBookingNotConfirmable
	}

	if err := s.confirmPending(tenantCtx, b, &shopifyOrderID, nil); err != nil {
		if errors.Is(err, ErrBookingNotPending) {
			return ErrBookingNotConfirmable
		}
		return err
	}
	return nil
}

// confirmPending moves the PENDING booking b to CONFIRMED, then starts the calendar
// event and queues the confirmation. The caller holds the tenant lock.
func (s *BookingService) confirmPending(tenantCtx *tenant.Context, b *booking.Booking, shopifyOrderID *string, validatedResources []*content.ResourceNode) error {
	traceID := b.ID
	lead, err := tenantCtx.LeadRepo().FindByID(b.LeadID)
	if err != nil {
		return fmt.Errorf("failed to load the lead of the booking: %w", err)
	}
	mailed := s.emailWorker != nil && lead != nil && lead.Email != ""

	// An in-person confirmation is queued with the confirmation itself. A remote one
	// carries the Meet link, so it waits for the Google sync.
	var confirmation []*emailoutbox.Message
	if mailed && b.AppointmentMode != booking.AppointmentModeRemote && !b.ConfirmationEmailSent {
		confirmation = append(confirmation, s.emailWorker.Message(EmailJob{
			To:           []string{lead.Email},
			Category:     "bookings",
			TemplateName: "booking-confirmed",
			Data:         s.buildBookingEmailData(tenantCtx, b, lead.FirstName, shopifyOrderID, validatedResources),
		}))
	}
	confirmed, err := tenantCtx.BookingRepo().ConfirmPending(tenantCtx.TenantID, traceID, shopifyOrderID, confirmation...)
	if err != nil {
		return fmt.Errorf("failed to confirm booking: %w", err)
	}
	if !confirmed {
		return ErrBookingNotPending
	}

	s.logger.System().Info("Booking confirmed", "traceId", traceID, "tenantId", tenantCtx.TenantID)
	if len(confirmation) > 0 {
		s.emailWorker.Wake(tenantCtx.TenantID)
	}

	// If a restart or a lost answer keeps this from running, FinishGoogleSyncs does it.
	utilities.Go("google calendar create "+traceID, s.logger.System(), func() {
		s.syncConfirmedBookingToGoogle(tenantCtx, traceID)
	})

	if mailed && b.AppointmentMode == booking.AppointmentModeRemote {
		// Sent by the Google sync once the event exists, or here once the wait is over. If
		// a restart loses both, BookingReconciliationWorker's sweep sends it.
		time.AfterFunc(remoteConfirmationEmailMaxWait, func() {
			defer utilities.Recover("remote booking confirmation "+traceID, s.logger.System(), nil)
			s.sendRemoteBookingConfirmationOnce(tenantCtx, traceID)
		})
	}

	return nil
}

// CheckCheckoutHold proves the caller may send the hold traceID to Shopify checkout: it
// exists (ErrBookingNotFound), is PENDING and within its hold timeout (ErrHoldExpired) or
// already IN_CHECKOUT, is in no other state (ErrBookingNotPending), and the caller holds
// its secret (ErrHoldSecretMismatch).
func (s *BookingService) CheckCheckoutHold(tenantCtx *tenant.Context, traceID, holdSecret string, now time.Time) error {
	mu := s.getTenantLock(tenantCtx.TenantID)
	mu.Lock()
	defer mu.Unlock()

	b, err := tenantCtx.BookingRepo().FindByID(tenantCtx.TenantID, traceID)
	if err != nil {
		return fmt.Errorf("failed to retrieve booking for checkout: %w", err)
	}
	if b == nil {
		return ErrBookingNotFound
	}
	switch b.Status {
	case booking.StatusPending:
		if !now.Before(b.CreatedAt.Add(config.BookingHoldTimeout)) {
			return ErrHoldExpired
		}
	case booking.StatusInCheckout:
	default:
		return ErrBookingNotPending
	}
	return checkHoldSecret(tenantCtx, traceID, holdSecret)
}

// MoveHoldToCheckout marks the hold as handed to Shopify checkout, once its cart exists.
// It reports false when the hold was no longer pending (already in checkout, or gone).
func (s *BookingService) MoveHoldToCheckout(tenantCtx *tenant.Context, traceID string) (bool, error) {
	mu := s.getTenantLock(tenantCtx.TenantID)
	mu.Lock()
	defer mu.Unlock()
	return tenantCtx.BookingRepo().MoveToCheckout(tenantCtx.TenantID, traceID)
}

// ReleaseHold drops a pending booking for the caller that holds its secret
// (ErrHoldSecretMismatch otherwise). A hold in Shopify checkout is not released
// (ErrHoldInCheckout). A hold that is already gone, or otherwise no longer pending, is
// not an error.
func (s *BookingService) ReleaseHold(tenantCtx *tenant.Context, traceID, holdSecret string) error {
	mu := s.getTenantLock(tenantCtx.TenantID)
	mu.Lock()
	defer mu.Unlock()

	repo := tenantCtx.BookingRepo()
	b, err := repo.FindByID(tenantCtx.TenantID, traceID)
	if err != nil {
		return fmt.Errorf("failed to retrieve booking for release: %w", err)
	}
	if b != nil && b.Status == booking.StatusInCheckout {
		return ErrHoldInCheckout
	}
	if b == nil || b.Status != booking.StatusPending {
		return nil
	}
	if err := checkHoldSecret(tenantCtx, traceID, holdSecret); err != nil {
		return err
	}
	return repo.DeletePendingByTraceID(tenantCtx.TenantID, traceID)
}

// ListBookings retrieves a paginated list of bookings for the administrative dashboard.
func (s *BookingService) ListBookings(tenantCtx *tenant.Context, limit, offset int, status string) ([]*booking.Booking, int, error) {
	repo := tenantCtx.BookingRepo()

	bookings, count, err := repo.FindAllPaginated(tenantCtx.TenantID, limit, offset, status)
	if err != nil {
		return nil, 0, fmt.Errorf("failed to list bookings: %w", err)
	}

	return bookings, count, nil
}

// GetMetrics calculates aggregated booking volume and conversion statistics.
func (s *BookingService) GetMetrics(tenantCtx *tenant.Context) (*booking.BookingMetrics, error) {
	repo := tenantCtx.BookingRepo()
	now := time.Now().UTC()

	metrics, err := repo.GetMetrics(tenantCtx.TenantID, now)
	if err != nil {
		return nil, fmt.Errorf("failed to calculate booking metrics: %w", err)
	}

	return metrics, nil
}

// CancelBooking cancels a booking from the admin dashboard. It takes the tenant lock, so
// it cannot interleave with a webhook's confirm.
func (s *BookingService) CancelBooking(tenantCtx *tenant.Context, traceID string) error {
	mu := s.getTenantLock(tenantCtx.TenantID)
	mu.Lock()
	defer mu.Unlock()

	b, err := tenantCtx.BookingRepo().FindByID(tenantCtx.TenantID, traceID)
	if err != nil {
		return fmt.Errorf("failed to retrieve booking for cancellation: %w", err)
	}
	if b == nil {
		return fmt.Errorf("booking not found for trace ID: %s", traceID)
	}
	if err := s.cancel(tenantCtx, b); err != nil {
		return err
	}
	s.logger.System().Info("Booking manually cancelled", "traceId", traceID, "tenantId", tenantCtx.TenantID)
	return nil
}

// CancelOrderBooking cancels the booking traceID because its Shopify order shopifyOrderID
// was cancelled or fully refunded. Only a booking that this order confirmed is touched,
// and one already cancelled is left as it is (no second email or calendar delete), so a
// redelivery changes nothing. It reports whether it cancelled the booking.
func (s *BookingService) CancelOrderBooking(tenantCtx *tenant.Context, traceID, shopifyOrderID string) (bool, error) {
	mu := s.getTenantLock(tenantCtx.TenantID)
	mu.Lock()
	defer mu.Unlock()

	b, err := tenantCtx.BookingRepo().FindByID(tenantCtx.TenantID, traceID)
	if err != nil {
		return false, fmt.Errorf("failed to retrieve booking for cancellation: %w", err)
	}
	if b == nil || b.Status == booking.StatusCancelled || b.ShopifyOrderID == nil || *b.ShopifyOrderID != shopifyOrderID {
		return false, nil
	}
	if err := s.cancel(tenantCtx, b); err != nil {
		return false, err
	}
	s.logger.System().Info("Booking cancelled by its Shopify order", "traceId", traceID, "shopifyOrderId", shopifyOrderID, "tenantId", tenantCtx.TenantID)
	return true, nil
}

// cancel sets b CANCELLED, queues the lead's cancellation email and deletes the calendar
// event. The caller holds the tenant lock. The email names the booking's time and its
// Shopify order, or no order for a free booking.
func (s *BookingService) cancel(tenantCtx *tenant.Context, b *booking.Booking) error {
	traceID := b.ID
	var emails []*emailoutbox.Message
	if s.emailWorker != nil {
		lead, err := tenantCtx.LeadRepo().FindByID(b.LeadID)
		if err != nil {
			return fmt.Errorf("failed to load the lead of the booking: %w", err)
		}
		if lead != nil {
			data := buildBookingTemplateData(tenantCtx, b, lead.FirstName, b.ShopifyOrderID)
			// Always present, empty for a free booking, so a template that names it
			// (an older override) still compiles.
			if _, ok := data["ShopifyOrderID"]; !ok {
				data["ShopifyOrderID"] = ""
			}
			emails = append(emails, s.emailWorker.Message(EmailJob{
				To:           []string{lead.Email},
				Category:     "bookings",
				TemplateName: "booking-cancelled",
				Data:         data,
			}))
		}
	}
	cancelled, err := tenantCtx.BookingRepo().Cancel(tenantCtx.TenantID, traceID, emails...)
	if err != nil {
		return fmt.Errorf("failed to cancel booking: %w", err)
	}
	if !cancelled {
		return nil // cancelled before, with its email
	}
	if len(emails) > 0 {
		s.emailWorker.Wake(tenantCtx.TenantID)
	}

	// If a restart or a lost answer keeps this from running, FinishGoogleSyncs does it.
	utilities.Go("google calendar delete "+traceID, s.logger.System(), func() {
		s.syncCancelledBookingToGoogle(tenantCtx, traceID)
	})
	return nil
}

// FinishGoogleSyncs does the calendar work of coming bookings that a restart or a lost
// database answer left undone, and returns how many bookings it took up. Doing it twice is
// harmless: a booking's event has one fixed id. A booking made before lostBefore whose
// create was claimed and never finished is taken up again.
func (s *BookingService) FinishGoogleSyncs(tenantCtx *tenant.Context, now time.Time) (int, error) {
	repo := tenantCtx.BookingRepo()
	if err := repo.ResetLostGoogleCreates(tenantCtx.TenantID, now, googleSyncLostBefore(now)); err != nil {
		return 0, err
	}
	creates, deletes, err := repo.FindUnfinishedGoogleSyncs(tenantCtx.TenantID, now)
	if err != nil {
		return 0, err
	}
	for _, traceID := range creates {
		s.syncConfirmedBookingToGoogle(tenantCtx, traceID)
	}
	for _, traceID := range deletes {
		s.syncCancelledBookingToGoogle(tenantCtx, traceID)
	}
	return len(creates) + len(deletes), nil
}

// googleSyncLostBefore is the creation time before which a booking's Google sync can no
// longer be the one its confirmation started.
func googleSyncLostBefore(now time.Time) time.Time {
	return now.Add(-(config.BookingHoldTimeout + 2*remoteConfirmationEmailMaxWait))
}

func (s *BookingService) syncConfirmedBookingToGoogle(tenantCtx *tenant.Context, traceID string) {
	repo := tenantCtx.BookingRepo()
	// One create per booking: only the call that claims it goes on.
	claimed, err := repo.ClaimGoogleCreate(tenantCtx.TenantID, traceID)
	if err != nil {
		s.logger.System().Warn("Failed to claim google create", "tenantId", tenantCtx.TenantID, "traceId", traceID, "error", err)
		return
	}
	if !claimed {
		return
	}

	b, err := repo.FindByID(tenantCtx.TenantID, traceID)
	if err != nil || b == nil {
		s.logger.System().Warn("Failed to load booking for google create", "tenantId", tenantCtx.TenantID, "traceId", traceID, "error", err)
		return
	}
	if b.Status == booking.StatusCancelled {
		return
	}

	lead, _ := tenantCtx.LeadRepo().FindByID(b.LeadID)
	resources, resErr := s.resourceService.GetByIDs(tenantCtx, b.ResourceIDs)
	if resErr != nil {
		s.logger.System().Warn("Failed to load resources for google calendar copy", "tenantId", tenantCtx.TenantID, "traceId", traceID, "error", resErr)
		resources = nil
	}
	summary, description := buildCalendarEventCopy(tenantCtx, b, lead, resources)

	eventID, meetURL, err := s.googleCalendarSvc.CreateBookingEvent(context.Background(), tenantCtx, b, summary, description)
	if err != nil {
		_ = repo.UpdateGoogleSyncFailure(tenantCtx.TenantID, traceID, booking.GoogleSyncFailed, err.Error())
		s.logger.System().Warn("Google create event failed", "tenantId", tenantCtx.TenantID, "traceId", traceID, "error", err)
		if b.AppointmentMode == booking.AppointmentModeRemote {
			s.sendRemoteBookingConfirmationOnce(tenantCtx, traceID)
		}
		return
	}
	if err := repo.UpdateGoogleSyncSuccess(tenantCtx.TenantID, traceID, eventID, meetURL); err != nil {
		s.logger.System().Warn("Failed to persist google sync success", "tenantId", tenantCtx.TenantID, "traceId", traceID, "error", err)
	}

	if b.AppointmentMode == booking.AppointmentModeRemote {
		s.sendRemoteBookingConfirmationOnce(tenantCtx, traceID)
	}
}

func (s *BookingService) syncCancelledBookingToGoogle(tenantCtx *tenant.Context, traceID string) {
	repo := tenantCtx.BookingRepo()
	if err := repo.UpdateGoogleDeletePending(tenantCtx.TenantID, traceID); err != nil {
		s.logger.System().Warn("Failed to mark google delete pending", "tenantId", tenantCtx.TenantID, "traceId", traceID, "error", err)
	}

	b, err := repo.FindByID(tenantCtx.TenantID, traceID)
	if err != nil || b == nil || b.GoogleSyncStatus == booking.GoogleSyncDeleteSynced {
		return
	}

	eventID := b.GoogleEventID
	if eventID == nil || *eventID == "" {
		lookupEventID, lookupErr := s.googleCalendarSvc.FindEventIDByBookingID(context.Background(), tenantCtx, traceID)
		if lookupErr != nil {
			_ = repo.UpdateGoogleSyncFailure(tenantCtx.TenantID, traceID, booking.GoogleSyncFailed, lookupErr.Error())
			return
		}
		eventID = lookupEventID
	}
	if eventID == nil || *eventID == "" {
		_ = repo.UpdateGoogleSyncFailure(tenantCtx.TenantID, traceID, booking.GoogleSyncFailed, "google event id not found for cancellation")
		return
	}

	if err := s.googleCalendarSvc.DeleteEvent(context.Background(), tenantCtx, *eventID); err != nil {
		_ = repo.UpdateGoogleSyncFailure(tenantCtx.TenantID, traceID, booking.GoogleSyncFailed, err.Error())
		s.logger.System().Warn("Google delete event failed", "tenantId", tenantCtx.TenantID, "traceId", traceID, "eventId", *eventID, "error", err)
		return
	}
	if err := repo.UpdateGoogleDeleteSuccess(tenantCtx.TenantID, traceID); err != nil {
		s.logger.System().Warn("Failed to persist google delete success", "tenantId", tenantCtx.TenantID, "traceId", traceID, "error", err)
	}
}

// buildCalendarEventCopy produces Google Calendar summary and description for the business owner.
func buildCalendarEventCopy(
	tenantCtx *tenant.Context,
	b *booking.Booking,
	lead *user.Lead,
	resources []*content.ResourceNode,
) (summary string, description string) {
	displayName, contactEmail := leadCalendarDisplayNameAndEmail(lead, b)
	byID := resourceNodesByID(resources)

	n := len(b.ResourceIDs)
	var summaryBody string
	switch {
	case n == 0:
		summaryBody = fmt.Sprintf("Booking – %s", displayName)
	case n == 1:
		id := b.ResourceIDs[0]
		st := strings.TrimSpace(resourceTitleForCalendar(byID[id], id))
		if st == "" {
			st = "Service"
		}
		summaryBody = fmt.Sprintf("%s – %s", st, displayName)
	default:
		summaryBody = fmt.Sprintf("%d services – %s", n, displayName)
	}
	if b.AppointmentMode == booking.AppointmentModeRemote {
		summary = "Remote · " + summaryBody
	} else {
		summary = summaryBody
	}

	bookingTZ := tenantCtx.Config.BrandConfig.Scheduling.Timezone
	if bookingTZ == "" {
		bookingTZ = "UTC"
	}
	loc, err := time.LoadLocation(bookingTZ)
	if err != nil {
		loc = time.UTC
		bookingTZ = "UTC"
	}
	startDisplay := b.StartTime.In(loc).Format("Jan 2, 2006 3:04 PM")
	endDisplay := b.EndTime.In(loc).Format("Jan 2, 2006 3:04 PM")
	bookingFor := fmt.Sprintf("%s to %s (%s)", startDisplay, endDisplay, bookingTZ)

	var formatLine string
	if b.AppointmentMode == booking.AppointmentModeRemote {
		formatLine = "Format: Remote (Google Meet link is on the calendar event)"
	} else {
		formatLine = "Format: In person"
	}

	svcBlock := formatBookingServicesList(b, resources, "\n")
	if svcBlock == "" {
		svcBlock = "Services:"
	}

	var contactLine string
	if strings.TrimSpace(contactEmail) != "" {
		contactLine = fmt.Sprintf("Contact: %s <%s>", displayName, strings.TrimSpace(contactEmail))
	} else {
		contactLine = fmt.Sprintf("Contact: %s", displayName)
	}

	blocks := []string{bookingFor, formatLine, svcBlock, contactLine}
	if b.ShopifyOrderID != nil && strings.TrimSpace(*b.ShopifyOrderID) != "" {
		oid := strings.TrimSpace(*b.ShopifyOrderID)
		blocks = append(blocks, fmt.Sprintf("Order: %s", oid))
	}
	blocks = append(blocks, fmt.Sprintf("Booking ref: %s", b.ID))
	description = strings.Join(blocks, "\n")
	return summary, description
}

func leadCalendarDisplayNameAndEmail(lead *user.Lead, b *booking.Booking) (displayName string, email string) {
	if lead != nil {
		email = strings.TrimSpace(lead.Email)
		fn := strings.TrimSpace(lead.FirstName)
		if fn != "" {
			displayName = fn
		} else if email != "" {
			if at := strings.Index(email, "@"); at > 0 {
				displayName = strings.TrimSpace(email[:at])
			}
		}
	}
	if displayName == "" {
		displayName = b.LeadID
	}
	return displayName, email
}

func resourceNodesByID(nodes []*content.ResourceNode) map[string]*content.ResourceNode {
	m := make(map[string]*content.ResourceNode, len(nodes))
	for _, n := range nodes {
		if n != nil {
			m[n.ID] = n
		}
	}
	return m
}

func resourceTitleForCalendar(r *content.ResourceNode, idFallback string) string {
	if r != nil && strings.TrimSpace(r.Title) != "" {
		return r.Title
	}
	return idFallback
}

func formatBookingServicesList(b *booking.Booking, resources []*content.ResourceNode, lineSep string) string {
	if len(b.ResourceIDs) == 0 {
		return ""
	}
	byID := resourceNodesByID(resources)
	var sb strings.Builder
	sb.WriteString("Services:")
	for _, id := range b.ResourceIDs {
		title := strings.TrimSpace(resourceTitleForCalendar(byID[id], id))
		sb.WriteString(lineSep)
		sb.WriteString("- ")
		sb.WriteString(title)
	}
	return sb.String()
}

func formatServiceResourcesList(services []*content.ResourceNode, lineSep string) string {
	if len(services) == 0 {
		return ""
	}
	sorted := append([]*content.ResourceNode(nil), services...)
	sort.SliceStable(sorted, func(i, j int) bool {
		return strings.ToLower(resourceTitleForCalendar(sorted[i], "")) < strings.ToLower(resourceTitleForCalendar(sorted[j], ""))
	})

	var sb strings.Builder
	sb.WriteString("Services:")
	for _, service := range sorted {
		title := strings.TrimSpace(resourceTitleForCalendar(service, service.ID))
		sb.WriteString(lineSep)
		sb.WriteString("- ")
		sb.WriteString(title)
	}
	return sb.String()
}

// formatServiceResourcesText is the email's service list: plain text, one line each;
// the email renderer escapes it and turns each line break into <br>.
func formatServiceResourcesText(services []*content.ResourceNode) string {
	return formatServiceResourcesList(services, "\n")
}

// formatPickupProductsText is the email's pickup list: plain text, one line each.
func formatPickupProductsText(lines []saleEntity.SaleProductLine) string {
	if len(lines) == 0 {
		return ""
	}
	var sb strings.Builder
	sb.WriteString("Local pickup:")
	for _, line := range lines {
		title := strings.TrimSpace(line.Title)
		if title == "" {
			title = line.ResourceID
		}
		sb.WriteString("\n")
		sb.WriteString("- ")
		sb.WriteString(title)
		if line.Quantity > 1 {
			sb.WriteString(fmt.Sprintf(" x%d", line.Quantity))
		}
	}
	return sb.String()
}

func (s *BookingService) buildBookingEmailData(
	tenantCtx *tenant.Context,
	b *booking.Booking,
	leadName string,
	shopifyOrderID *string,
	preloadedResources []*content.ResourceNode,
) map[string]any {
	data := buildBookingTemplateData(tenantCtx, b, leadName, shopifyOrderID)
	if len(b.ResourceIDs) == 0 {
		return data
	}

	resources := preloadedResources
	if resources == nil {
		var err error
		resources, err = s.resourceService.GetByIDs(tenantCtx, b.ResourceIDs)
		if err != nil {
			s.logger.System().Warn("Failed to load resources for booking email",
				"tenantId", tenantCtx.TenantID, "traceId", b.ID, "error", err)
			return data
		}
	}

	serviceResources, err := s.resolveBookingServiceResources(tenantCtx, resources)
	if err != nil {
		s.logger.System().Warn("Failed to resolve service resources for booking email",
			"tenantId", tenantCtx.TenantID, "traceId", b.ID, "error", err)
		return data
	}

	if display := formatServiceResourcesText(serviceResources); display != "" {
		data["ServicesDisplay"] = display
	}

	sale, err := tenantCtx.SaleRepo().FindByBookingID(tenantCtx.TenantID, b.ID)
	if err != nil {
		s.logger.System().Warn("Failed to load sale for booking email",
			"tenantId", tenantCtx.TenantID, "traceId", b.ID, "error", err)
		return data
	}
	if sale != nil {
		pickupLines := make([]saleEntity.SaleProductLine, 0)
		for _, line := range sale.Products {
			if line.IsLocalPickup {
				pickupLines = append(pickupLines, line)
			}
		}
		if display := formatPickupProductsText(pickupLines); display != "" {
			data["PickupProductsDisplay"] = display
		}
	}
	return data
}

func buildBookingTemplateData(
	tenantCtx *tenant.Context,
	b *booking.Booking,
	leadName string,
	shopifyOrderID *string,
) map[string]any {
	bookingTZ := tenantCtx.Config.BrandConfig.Scheduling.Timezone
	if bookingTZ == "" {
		bookingTZ = "UTC"
	}
	loc, err := time.LoadLocation(bookingTZ)
	if err != nil {
		loc = time.UTC
		bookingTZ = "UTC"
	}
	startDisplay := b.StartTime.In(loc).Format("Jan 2, 2006 3:04 PM")
	endDisplay := b.EndTime.In(loc).Format("Jan 2, 2006 3:04 PM")
	bookingFor := fmt.Sprintf("%s to %s (%s)", startDisplay, endDisplay, bookingTZ)
	data := map[string]any{
		"LeadName":                leadName,
		"BookingID":               b.ID,
		"BookingTimezone":         bookingTZ,
		"BookingStartDisplay":     startDisplay,
		"BookingEndDisplay":       endDisplay,
		"BookingForDisplayString": bookingFor,
	}
	if shopifyOrderID != nil {
		data["ShopifyOrderID"] = *shopifyOrderID
	}
	if b.GoogleMeetURL != nil {
		data["GoogleMeetURL"] = *b.GoogleMeetURL
	}
	return data
}
