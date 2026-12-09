package services

import (
	"bytes"
	"encoding/csv"
	"fmt"
	"strings"
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/observability/logging"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/persistence/database"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
)

// LeadMetrics is the lead figure of the analytics dashboard.
type LeadMetrics struct {
	TotalLeads int `json:"totalLeads"`
}

// LeadAnalyticsService counts and lists a tenant's leads.
type LeadAnalyticsService struct {
	logger *logging.ChanneledLogger
}

// NewLeadAnalyticsService creates a new instance of LeadAnalyticsService.
func NewLeadAnalyticsService(logger *logging.ChanneledLogger) *LeadAnalyticsService {
	return &LeadAnalyticsService{
		logger: logger,
	}
}

// ComputeLeadMetrics counts the tenant's leads. A count that cannot be read is an
// error, never a zero.
func (s *LeadAnalyticsService) ComputeLeadMetrics(tenantCtx *tenant.Context) (*LeadMetrics, error) {
	ctx, cancel := database.QueryContext()
	defer cancel()

	start := time.Now()

	var totalLeads int
	if err := tenantCtx.Database.Conn.QueryRowContext(ctx, `SELECT COUNT(*) FROM leads`).Scan(&totalLeads); err != nil {
		return nil, fmt.Errorf("failed to count leads: %w", err)
	}

	s.logger.Analytics().Info("Successfully computed lead metrics", "tenantId", tenantCtx.TenantID, "totalLeads", totalLeads, "duration", time.Since(start))
	s.logger.Perf().Info("Performance for ComputeLeadMetrics", "duration", time.Since(start), "tenantId", tenantCtx.TenantID, "success", true)

	return &LeadMetrics{TotalLeads: totalLeads}, nil
}

// LeadRow is one lead of the leads export.
type LeadRow struct {
	ID        string `json:"id"`
	FirstName string `json:"firstName"`
	Email     string `json:"email"`
	CreatedAt string `json:"createdAt"`
}

// ListLeads returns the leads export: one row per lead, newest first. The CSV
// download and the on-screen list both show exactly these rows. A row that cannot be
// read is an error; the list is never cut short silently.
func (s *LeadAnalyticsService) ListLeads(tenantCtx *tenant.Context) ([]LeadRow, error) {
	ctx, cancel := database.QueryContext()
	defer cancel()

	rows, err := tenantCtx.Database.Conn.QueryContext(ctx, `
		SELECT id, first_name, email, created_at
		FROM leads
		ORDER BY created_at DESC, id
	`)
	if err != nil {
		return nil, fmt.Errorf("failed to list leads: %w", err)
	}
	defer func() { _ = rows.Close() }()

	leads := []LeadRow{}
	for rows.Next() {
		var lead LeadRow
		if err := rows.Scan(&lead.ID, &lead.FirstName, &lead.Email, &lead.CreatedAt); err != nil {
			return nil, fmt.Errorf("failed to read a lead: %w", err)
		}
		leads = append(leads, lead)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("failed to list leads: %w", err)
	}
	return leads, nil
}

// GenerateLeadsCSV writes the leads export as CSV: a header and one record per lead,
// quoted by encoding/csv. A field that a spreadsheet would run as a formula is
// written as text (see csvText).
func (s *LeadAnalyticsService) GenerateLeadsCSV(tenantCtx *tenant.Context) ([]byte, error) {
	leads, err := s.ListLeads(tenantCtx)
	if err != nil {
		return nil, err
	}

	var buffer bytes.Buffer
	writer := csv.NewWriter(&buffer)
	if err := writer.Write([]string{"ID", "First Name", "Email", "Created At"}); err != nil {
		return nil, err
	}
	for _, lead := range leads {
		record := []string{csvText(lead.ID), csvText(lead.FirstName), csvText(lead.Email), csvText(lead.CreatedAt)}
		if err := writer.Write(record); err != nil {
			return nil, err
		}
	}
	writer.Flush()
	if err := writer.Error(); err != nil {
		return nil, err
	}
	return buffer.Bytes(), nil
}

// csvText keeps a spreadsheet from running a field as a formula: a field that starts
// with =, +, -, @, a tab or a carriage return gets a leading apostrophe, which
// spreadsheets read as "this cell is text". A lead's first name comes from a public
// form, so it can hold anything.
func csvText(field string) string {
	if field != "" && strings.ContainsRune("=+-@\t\r", rune(field[0])) {
		return "'" + field
	}
	return field
}
