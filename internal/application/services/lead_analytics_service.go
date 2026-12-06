package services

import (
	"fmt"
	"strings"
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/observability/logging"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/utilities"
)

// LeadMetrics contains aggregated metrics regarding leads.
type LeadMetrics struct {
	TotalLeads       int            `json:"totalLeads"`
	NewLeads         int            `json:"newLeads"`
	ConversionRate   float64        `json:"conversionRate"`
	LeadSources      map[string]int `json:"leadSources"`
	ConversionFunnel map[string]int `json:"conversionFunnel"`
	Attribution      map[string]any `json:"attribution"`
}

// LeadAnalyticsService handles analysis of lead generation and behavior.
type LeadAnalyticsService struct {
	logger *logging.ChanneledLogger
}

// NewLeadAnalyticsService creates a new instance of LeadAnalyticsService.
func NewLeadAnalyticsService(logger *logging.ChanneledLogger) *LeadAnalyticsService {
	return &LeadAnalyticsService{
		logger: logger,
	}
}

// ComputeLeadMetrics calculates lead-related metrics for a given time range.
func (s *LeadAnalyticsService) ComputeLeadMetrics(tenantCtx *tenant.Context, startHour, endHour int) (*LeadMetrics, error) {
	start := time.Now()
	hourKeys := utilities.GetHourKeysForCustomRange(startHour, endHour)

	totalVisitors := s.getTotalVisitors(tenantCtx, hourKeys)
	totalLeads := s.getTotalLeads(tenantCtx)
	newLeads := s.getNewLeads(tenantCtx, hourKeys)

	var conversionRate float64
	if totalVisitors > 0 {
		conversionRate = float64(totalLeads) / float64(totalVisitors) * 100
	}

	leadSources := s.getLeadSources(tenantCtx)
	conversionFunnel := s.getConversionFunnel(tenantCtx, hourKeys)
	attribution := s.getAttribution(tenantCtx)

	s.logger.Analytics().Info("Successfully computed lead metrics", "tenantId", tenantCtx.TenantID, "startHour", startHour, "endHour", endHour, "totalLeads", totalLeads, "newLeads", newLeads, "conversionRate", conversionRate, "duration", time.Since(start))
	s.logger.Perf().Info("Performance for ComputeLeadMetrics", "duration", time.Since(start), "tenantId", tenantCtx.TenantID, "success", true)

	return &LeadMetrics{
		TotalLeads:       totalLeads,
		NewLeads:         newLeads,
		ConversionRate:   conversionRate,
		LeadSources:      leadSources,
		ConversionFunnel: conversionFunnel,
		Attribution:      attribution,
	}, nil
}

func (s *LeadAnalyticsService) getTotalVisitors(tenantCtx *tenant.Context, hourKeys []string) int {
	uniqueVisitors := make(map[string]bool)

	epinetRepo := tenantCtx.EpinetRepo()
	epinets, err := epinetRepo.FindAll(tenantCtx.TenantID)
	if err != nil {
		return 0
	}

	for _, epinet := range epinets {
		if epinet == nil {
			continue
		}
		bins, _ := tenantCtx.CacheManager.GetHourlyEpinetRange(tenantCtx.TenantID, epinet.ID, hourKeys)
		for _, bin := range bins {
			for _, stepData := range bin.Data.Steps {
				for visitorID := range stepData.Visitors {
					uniqueVisitors[visitorID] = true
				}
			}
		}
	}

	return len(uniqueVisitors)
}

func (s *LeadAnalyticsService) getTotalLeads(tenantCtx *tenant.Context) int {
	query := `SELECT COUNT(*) FROM leads`

	var count int
	err := tenantCtx.Database.Conn.QueryRow(query).Scan(&count)
	if err != nil {
		return 0
	}

	return count
}

func (s *LeadAnalyticsService) getNewLeads(tenantCtx *tenant.Context, hourKeys []string) int {
	if len(hourKeys) == 0 {
		return 0
	}

	oldestHourKey := hourKeys[len(hourKeys)-1]
	oldestTime, err := time.Parse("2006-01-02-15", oldestHourKey)
	if err != nil {
		return 0
	}

	query := `SELECT COUNT(*) FROM leads WHERE created_at >= ?`

	var count int
	err = tenantCtx.Database.Conn.QueryRow(query, oldestTime.Format("2006-01-02 15:04:05")).Scan(&count)
	if err != nil {
		return 0
	}

	return count
}

func (s *LeadAnalyticsService) getLeadSources(tenantCtx *tenant.Context) map[string]int {
	leadSources := make(map[string]int)

	query := `
		SELECT COALESCE(v.campaign_id, 'direct') as source, COUNT(*) as count
		FROM fingerprints f
		LEFT JOIN visits v ON f.id = v.fingerprint_id
		WHERE f.lead_id IS NOT NULL
		GROUP BY COALESCE(v.campaign_id, 'direct')
	`

	rows, err := tenantCtx.Database.Conn.Query(query)
	if err != nil {
		return leadSources
	}
	defer func() {
		if err := rows.Close(); err != nil {
			// Log the error appropriately
			s.logger.Database().Error("Failed to close rows", "error", err)
		}
	}()

	for rows.Next() {
		var source string
		var count int
		if err := rows.Scan(&source, &count); err != nil {
			continue
		}
		leadSources[source] = count
	}

	return leadSources
}

func (s *LeadAnalyticsService) getConversionFunnel(tenantCtx *tenant.Context, hourKeys []string) map[string]int {
	funnel := map[string]int{
		"visitors":  s.getTotalVisitors(tenantCtx, hourKeys),
		"engaged":   s.getEngagedVisitors(tenantCtx, hourKeys),
		"leads":     s.getTotalLeads(tenantCtx),
		"activated": s.getActivatedLeads(tenantCtx),
	}

	return funnel
}

func (s *LeadAnalyticsService) getEngagedVisitors(tenantCtx *tenant.Context, hourKeys []string) int {
	engagedVisitors := make(map[string]bool)

	epinetRepo := tenantCtx.EpinetRepo()
	epinets, err := epinetRepo.FindAll(tenantCtx.TenantID)
	if err != nil {
		return 0
	}

	for _, epinet := range epinets {
		if epinet == nil {
			continue
		}
		bins, _ := tenantCtx.CacheManager.GetHourlyEpinetRange(tenantCtx.TenantID, epinet.ID, hourKeys)
		for _, bin := range bins {
			visitorEventCount := make(map[string]int)
			for _, stepData := range bin.Data.Steps {
				for visitorID := range stepData.Visitors {
					visitorEventCount[visitorID]++
				}
			}

			for visitorID, eventCount := range visitorEventCount {
				if eventCount >= 3 {
					engagedVisitors[visitorID] = true
				}
			}
		}
	}

	return len(engagedVisitors)
}

func (s *LeadAnalyticsService) getActivatedLeads(tenantCtx *tenant.Context) int {
	query := `
		SELECT COUNT(DISTINCT f.id)
		FROM fingerprints f
		JOIN leads l ON f.lead_id = l.id
		WHERE f.lead_id IS NOT NULL
		AND l.first_name != ''
		AND l.email != ''
	`

	var count int
	err := tenantCtx.Database.Conn.QueryRow(query).Scan(&count)
	if err != nil {
		return 0
	}

	return count
}

func (s *LeadAnalyticsService) getAttribution(tenantCtx *tenant.Context) map[string]any {
	attribution := make(map[string]any)

	attribution["direct"] = 0
	attribution["campaign"] = 0
	attribution["referral"] = 0

	query := `
		SELECT 
			CASE 
				WHEN v.campaign_id IS NOT NULL THEN 'campaign'
				ELSE 'direct'
			END as attribution_type,
			COUNT(*) as count
		FROM fingerprints f
		LEFT JOIN visits v ON f.id = v.fingerprint_id
		WHERE f.lead_id IS NOT NULL
		GROUP BY attribution_type
	`

	rows, err := tenantCtx.Database.Conn.Query(query)
	if err != nil {
		return attribution
	}
	defer func() {
		if err := rows.Close(); err != nil {
			// Log the error appropriately
			s.logger.Database().Error("Failed to close rows", "error", err)
		}
	}()

	for rows.Next() {
		var attributionType string
		var count int
		if err := rows.Scan(&attributionType, &count); err != nil {
			continue
		}
		attribution[attributionType] = count
	}

	return attribution
}

// LeadRow is one row of the leads export: a lead and the source of one of its visits.
type LeadRow struct {
	ID        string `json:"id"`
	FirstName string `json:"firstName"`
	Email     string `json:"email"`
	CreatedAt string `json:"createdAt"`
	Source    string `json:"source"`
}

// ListLeads returns the rows of the leads export, newest lead first. The CSV download
// and the on-screen list both show exactly these rows.
func (s *LeadAnalyticsService) ListLeads(tenantCtx *tenant.Context) ([]LeadRow, error) {
	query := `
		SELECT l.id, l.first_name, l.email, l.created_at,
		       COALESCE(v.campaign_id, 'direct') as source
		FROM leads l
		LEFT JOIN fingerprints f ON l.id = f.lead_id
		LEFT JOIN visits v ON f.id = v.fingerprint_id
		ORDER BY l.created_at DESC
	`

	rows, err := tenantCtx.Database.Conn.Query(query)
	if err != nil {
		return nil, err
	}
	defer func() {
		if err := rows.Close(); err != nil {
			// Log the error appropriately
			s.logger.Database().Error("Failed to close rows", "error", err)
		}
	}()

	leads := []LeadRow{}
	for rows.Next() {
		var lead LeadRow
		if err := rows.Scan(&lead.ID, &lead.FirstName, &lead.Email, &lead.CreatedAt, &lead.Source); err != nil {
			continue
		}
		leads = append(leads, lead)
	}
	return leads, nil
}

// GenerateLeadsCSV exports lead data in CSV format.
func (s *LeadAnalyticsService) GenerateLeadsCSV(tenantCtx *tenant.Context) ([]byte, error) {
	leads, err := s.ListLeads(tenantCtx)
	if err != nil {
		return nil, err
	}

	var csvContent strings.Builder
	csvContent.WriteString("ID,First Name,Email,Created At,Source\n")
	for _, lead := range leads {
		csvContent.WriteString(fmt.Sprintf("%s,%s,%s,%s,%s\n", lead.ID, lead.FirstName, lead.Email, lead.CreatedAt, lead.Source))
	}

	return []byte(csvContent.String()), nil
}
