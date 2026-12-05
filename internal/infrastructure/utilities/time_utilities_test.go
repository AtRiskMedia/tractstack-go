package utilities

import (
	"math"
	"testing"
)

// No input makes the hour-key loop run past MaxAnalyticsHour+1 keys; before the
// clamp, an offset near the int limit made it endless.
func TestHourKeysForCustomRangeBounded(t *testing.T) {
	for _, tc := range []struct {
		start, end int
		want       int
	}{
		{168, 0, 169},
		{673, 0, 674},
		{674, 0, 674},
		{2000000000, 0, 674},
		{math.MaxInt, math.MinInt, 674},
		{math.MinInt, math.MaxInt, 674},
		{math.MaxInt, math.MaxInt, 1},
		{-5, -9, 1},
		{0, 0, 1},
		{24, 700, 650},
	} {
		keys := GetHourKeysForCustomRange(tc.start, tc.end)
		if len(keys) != tc.want {
			t.Errorf("GetHourKeysForCustomRange(%d, %d): %d keys; want %d", tc.start, tc.end, len(keys), tc.want)
		}
		if len(keys) > MaxAnalyticsHour+1 {
			t.Errorf("GetHourKeysForCustomRange(%d, %d): %d keys, more than %d", tc.start, tc.end, len(keys), MaxAnalyticsHour+1)
		}
	}
}
