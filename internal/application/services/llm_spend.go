package services

import (
	"strings"
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
)

// llmPrices are US dollars for a million tokens, in and out, at each vendor's list price
// on 2026-12-26. A dated or longer name of a model is priced as the model.
var llmPrices = map[string][2]float64{
	"claude-opus-5-5":   {4, 20},
	"claude-sonnet-5-5": {2, 10},
	"gpt-6.2-sol":       {2, 10},
	"gemini-4-hydrogen": {1.5, 7.5},
}

// priceOf is what a call came to, in millionths of a dollar.
func priceOf(model string, in, out int) int64 {
	for name, price := range llmPrices {
		if strings.HasPrefix(model, name) {
			return int64(float64(in)*price[0] + float64(out)*price[1])
		}
	}
	return 0
}

// keepSpend adds a call to the site's account of the day. A call is never failed for it.
func (s *LLMService) keepSpend(t *tenant.Context, r *LLMResult) {
	if t.Database == nil || t.Database.Conn == nil {
		return
	}
	if _, err := t.Database.Conn.Exec(`INSERT INTO llm_spend (day, vendor, model, calls, input_tokens, output_tokens, cost) VALUES (?, ?, ?, 1, ?, ?, ?)
		ON CONFLICT(day, vendor, model) DO UPDATE SET calls = calls + 1, input_tokens = input_tokens + excluded.input_tokens, output_tokens = output_tokens + excluded.output_tokens, cost = cost + excluded.cost`,
		time.Now().UTC().Format(time.DateOnly), string(r.Vendor), r.Model, r.InputTokens, r.OutputTokens, r.Cost); err != nil {
		s.logger.System().Error("Could not keep what a text model call cost", "tenantId", t.TenantID, "error", err)
	}
}

// LLMSpend is what one service has written for a site this month.
type LLMSpend struct {
	Vendor string `json:"vendor"`
	Calls  int64  `json:"calls"`
	// Cost is in millionths of a US dollar.
	Cost int64 `json:"cost"`
}

// SpentThisMonth gives the calendar month's account (UTC), a row for each service used.
func SpentThisMonth(t *tenant.Context) ([]LLMSpend, error) {
	spent := []LLMSpend{}
	if t.Database == nil || t.Database.Conn == nil {
		return spent, nil
	}
	rows, err := t.Database.Conn.Query(`SELECT vendor, SUM(calls), SUM(cost) FROM llm_spend WHERE day >= ? GROUP BY vendor ORDER BY vendor`, time.Now().UTC().Format("2006-01")+"-01")
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var one LLMSpend
		if err := rows.Scan(&one.Vendor, &one.Calls, &one.Cost); err != nil {
			return nil, err
		}
		spent = append(spent, one)
	}
	return spent, rows.Err()
}
