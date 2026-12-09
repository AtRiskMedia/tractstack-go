package sale

import (
	"encoding/json"
	"fmt"
	"math/big"
	"strings"
	"time"

	saleEntity "github.com/AtRiskMedia/tractstack-go/internal/domain/entities/sale"
)

// minorAmount is a decimal amount held exactly: value / 10^scale. Shopify sends money
// as decimal strings whose number of decimal places is the currency's ("5000" for JPY,
// "25.00" for USD, "1.250" for KWD), so the scale is read from the string, never
// assumed.
type minorAmount struct {
	value *big.Int
	scale int
}

func zeroAmount() minorAmount { return minorAmount{value: new(big.Int)} }

// parseMinorAmount parses a non-negative decimal string such as "25.00" or "5000".
func parseMinorAmount(raw string) (minorAmount, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return minorAmount{}, fmt.Errorf("empty amount")
	}
	whole, frac, hasPoint := strings.Cut(s, ".")
	if whole == "" || (hasPoint && frac == "") || !allDigits(whole) || !allDigits(frac) {
		return minorAmount{}, fmt.Errorf("amount %q is not a decimal number", raw)
	}
	value, ok := new(big.Int).SetString(whole+frac, 10)
	if !ok {
		return minorAmount{}, fmt.Errorf("amount %q is not a decimal number", raw)
	}
	return minorAmount{value: value, scale: len(frac)}, nil
}

func allDigits(s string) bool {
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// rescaled returns the amount with the given (larger or equal) scale.
func (a minorAmount) rescaled(scale int) *big.Int {
	if a.value == nil {
		return new(big.Int)
	}
	if scale <= a.scale {
		return new(big.Int).Set(a.value)
	}
	factor := new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(scale-a.scale)), nil)
	return new(big.Int).Mul(a.value, factor)
}

func (a minorAmount) plus(b minorAmount) minorAmount {
	scale := max(a.scale, b.scale)
	return minorAmount{value: new(big.Int).Add(a.rescaled(scale), b.rescaled(scale)), scale: scale}
}

func (a minorAmount) minus(b minorAmount) minorAmount {
	scale := max(a.scale, b.scale)
	return minorAmount{value: new(big.Int).Sub(a.rescaled(scale), b.rescaled(scale)), scale: scale}
}

func (a minorAmount) cmp(b minorAmount) int {
	scale := max(a.scale, b.scale)
	return a.rescaled(scale).Cmp(b.rescaled(scale))
}

func (a minorAmount) isZero() bool { return a.value == nil || a.value.Sign() == 0 }

func (a minorAmount) times(n int) minorAmount {
	return minorAmount{value: new(big.Int).Mul(a.rescaled(a.scale), big.NewInt(int64(n))), scale: a.scale}
}

// average divides by count, rounding half up in the smallest unit.
func (a minorAmount) average(count int) minorAmount {
	if count <= 0 {
		return minorAmount{value: new(big.Int), scale: a.scale}
	}
	n := big.NewInt(int64(count))
	doubled := new(big.Int).Mul(a.rescaled(a.scale), big.NewInt(2))
	doubled.Add(doubled, n)
	return minorAmount{value: doubled.Quo(doubled, new(big.Int).Mul(n, big.NewInt(2))), scale: a.scale}
}

// format writes the amount with the given number of decimal places (at least its own).
func (a minorAmount) format(scale int) string {
	scale = max(scale, a.scale)
	digits := a.rescaled(scale).String()
	if scale == 0 {
		return digits
	}
	if len(digits) <= scale {
		digits = strings.Repeat("0", scale-len(digits)+1) + digits
	}
	return digits[:len(digits)-scale] + "." + digits[len(digits)-scale:]
}

// saleSums is one sale's contribution to the metrics.
type saleSums struct {
	total       minorAmount
	pickup      minorAmount
	month       bool
	year        bool
	localPickup bool
}

// saleRowSums reads one sale row: its total net of refundedAmount, its local pickup
// line total and its currency (the first line that names one; empty when none does).
func saleRowSums(totalAmount, refundedAmount, productsJSON string, createdAt, monthStart, yearStart time.Time) (saleSums, string, error) {
	gross, err := parseMinorAmount(totalAmount)
	if err != nil {
		return saleSums{}, "", fmt.Errorf("total: %w", err)
	}
	refunded, err := parseMinorAmount(refundedAmount)
	if err != nil {
		return saleSums{}, "", fmt.Errorf("refunded: %w", err)
	}
	total := gross.minus(refunded)
	var products []saleEntity.SaleProductLine
	if err := json.Unmarshal([]byte(productsJSON), &products); err != nil {
		return saleSums{}, "", fmt.Errorf("products: %w", err)
	}
	row := saleSums{
		total:  total,
		pickup: zeroAmount(),
		month:  !createdAt.Before(monthStart),
		year:   !createdAt.Before(yearStart),
	}
	currency := ""
	for _, product := range products {
		if code := strings.TrimSpace(product.CurrencyCode); currency == "" && code != "" {
			currency = code
		}
		if !product.IsLocalPickup {
			continue
		}
		price, err := parseMinorAmount(product.Price)
		if err != nil {
			return saleSums{}, "", fmt.Errorf("local pickup price: %w", err)
		}
		row.pickup = row.pickup.plus(price.times(product.Quantity))
		row.localPickup = true
	}
	return row, currency, nil
}

// currencySums holds one currency's totals; scale is the most decimal places seen, so
// every total of the currency is written alike.
type currencySums struct {
	month, year, allTime, pickupMonth minorAmount
	monthCount, rows, scale           int
}

func (c *currencySums) add(row saleSums) {
	if c.month.value == nil {
		c.month, c.year, c.allTime, c.pickupMonth = zeroAmount(), zeroAmount(), zeroAmount(), zeroAmount()
	}
	c.rows++
	c.scale = max(c.scale, row.total.scale, row.pickup.scale)
	c.allTime = c.allTime.plus(row.total)
	if row.year {
		c.year = c.year.plus(row.total)
	}
	if row.month {
		c.month = c.month.plus(row.total)
		c.monthCount++
		if row.localPickup {
			c.pickupMonth = c.pickupMonth.plus(row.pickup)
		}
	}
}

// shopCurrency is the currency with the most sales (ties to the first by code), or
// empty when there are none.
func shopCurrency(byCurrency map[string]*currencySums) string {
	shop := ""
	for currency, sums := range byCurrency {
		if shop == "" || sums.rows > byCurrency[shop].rows || (sums.rows == byCurrency[shop].rows && currency < shop) {
			shop = currency
		}
	}
	return shop
}
