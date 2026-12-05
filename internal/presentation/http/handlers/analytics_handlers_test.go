package handlers

import (
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
)

// Ranges are clamped before the ordering fix, so no value overflows endHour + 1 or
// reaches the hour-key loop past 674 keys; a value that is not an int is an error.
func TestParseTimeRangeClamps(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, tc := range []struct {
		query     string
		wantStart int
		wantEnd   int
		wantErr   string
	}{
		{"", 168, 0, ""},
		{"startHour=169&endHour=0", 169, 0, ""},
		{"startHour=673&endHour=0", 673, 0, ""},
		{"startHour=674&endHour=0", 673, 0, ""},
		{"startHour=700&endHour=0", 673, 0, ""},
		{"startHour=2000000000", 673, 0, ""},
		{"endHour=2000000000", 673, 672, ""},
		{"startHour=9223372036854775807", 673, 0, ""},
		{"endHour=9223372036854775807", 673, 672, ""},
		{"startHour=9223372036854775807&endHour=9223372036854775807", 673, 672, ""},
		{"startHour=-5", 168, 0, ""},
		{"startHour=-5&endHour=-5", 168, 0, ""},
		{"startHour=24&endHour=48", 49, 48, ""},
		{"startHour=abc", 0, 0, "invalid startHour"},
		{"endHour=abc", 0, 0, "invalid endHour"},
		{"startHour=99999999999999999999", 0, 0, "invalid startHour"},
		{"endHour=99999999999999999999", 0, 0, "invalid endHour"},
	} {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest("GET", "/analytics/all?"+tc.query, nil)

		done := make(chan struct{})
		var start, end int
		var err error
		go func() {
			defer close(done)
			start, end, err = parseTimeRange(c)
		}()
		select {
		case <-done:
		case <-time.After(time.Second):
			t.Fatalf("%q: parseTimeRange did not return within 1 s", tc.query)
		}

		if tc.wantErr != "" {
			if err == nil || err.Error() != tc.wantErr {
				t.Errorf("%q: error %v; want %q", tc.query, err, tc.wantErr)
			}
			continue
		}
		if err != nil {
			t.Errorf("%q: unexpected error %v", tc.query, err)
			continue
		}
		if start != tc.wantStart || end != tc.wantEnd {
			t.Errorf("%q: (%d, %d); want (%d, %d)", tc.query, start, end, tc.wantStart, tc.wantEnd)
		}
	}
}
