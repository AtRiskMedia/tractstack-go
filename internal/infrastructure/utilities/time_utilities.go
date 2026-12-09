// Package utilities provides time and hour key formatting utilities
package utilities

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// MaxAnalyticsHour is the oldest analytics hour offset kept and served (0 is the
// current hour). Analytics ranges and warms cover offsets 0..MaxAnalyticsHour.
const MaxAnalyticsHour = 673

// FormatHourKey formats a time as an hour key in YYYY-MM-DD-HH format
func FormatHourKey(t time.Time) string {
	return fmt.Sprintf("%d-%02d-%02d-%02d", t.Year(), t.Month(), t.Day(), t.Hour())
}

// ParseHourKeyToDate parses an hour key back to a time
func ParseHourKeyToDate(hourKey string) (time.Time, error) {
	parts := strings.Split(hourKey, "-")
	if len(parts) != 4 {
		return time.Time{}, fmt.Errorf("invalid hour key format: %s", hourKey)
	}

	year, err := strconv.Atoi(parts[0])
	if err != nil {
		return time.Time{}, fmt.Errorf("invalid year in hour key: %s", hourKey)
	}

	month, err := strconv.Atoi(parts[1])
	if err != nil {
		return time.Time{}, fmt.Errorf("invalid month in hour key: %s", hourKey)
	}

	day, err := strconv.Atoi(parts[2])
	if err != nil {
		return time.Time{}, fmt.Errorf("invalid day in hour key: %s", hourKey)
	}

	hour, err := strconv.Atoi(parts[3])
	if err != nil {
		return time.Time{}, fmt.Errorf("invalid hour in hour key: %s", hourKey)
	}

	return time.Date(year, time.Month(month), day, hour, 0, 0, 0, time.UTC), nil
}

// GetCurrentHourKey returns the current hour as a formatted key
func GetCurrentHourKey() string {
	now := time.Now().UTC()
	currentHour := time.Date(now.Year(), now.Month(), now.Day(), now.Hour(), 0, 0, 0, time.UTC)
	return FormatHourKey(currentHour)
}

// GetHourKeysForTimeRange generates hour keys for the last N hours from now
func GetHourKeysForTimeRange(hours int) []string {
	var hourKeys []string
	now := time.Now().UTC()
	endHour := now.Truncate(time.Hour) // Current hour, inclusive
	startHour := endHour.Add(-time.Duration(hours) * time.Hour)

	for t := startHour; !t.After(endHour); t = t.Add(time.Hour) {
		hourKey := FormatHourKey(t)
		hourKeys = append(hourKeys, hourKey)
	}

	return hourKeys
}

// GetHourKeysForCustomRange generates hour keys for a custom range, oldest first,
// counted back from the current hour.
func GetHourKeysForCustomRange(startHour, endHour int) []string {
	return GetHourKeysForCustomRangeAt(time.Now(), startHour, endHour)
}

// GetHourKeysForCustomRangeAt generates hour keys for a custom range, oldest first,
// counted back from the hour that holds now. Both offsets are clamped to
// [0, MaxAnalyticsHour], so no input gives more than MaxAnalyticsHour+1 keys.
func GetHourKeysForCustomRangeAt(now time.Time, startHour, endHour int) []string {
	var hourKeys []string
	startHour = clampAnalyticsHour(startHour)
	endHour = clampAnalyticsHour(endHour)

	currentHour := now.UTC().Truncate(time.Hour)

	// Ensure proper order (min to max)
	minHour := endHour
	maxHour := startHour
	if startHour < endHour {
		minHour = startHour
		maxHour = endHour
	}

	for i := maxHour; i >= minHour; i-- {
		hourTime := currentHour.Add(-time.Duration(i) * time.Hour)
		hourKey := FormatHourKey(hourTime)
		hourKeys = append(hourKeys, hourKey)
	}

	return hourKeys
}

func clampAnalyticsHour(hour int) int {
	return min(max(hour, 0), MaxAnalyticsHour)
}

// GetMissingHoursFromZero finds missing hours from hour 0 to first cached hour
// Returns slice of hour keys that need to be loaded
func GetMissingHoursFromZero() []string {
	var missingHours []string
	now := time.Now().UTC()
	currentHour := time.Date(now.Year(), now.Month(), now.Day(), now.Hour(), 0, 0, 0, time.UTC)

	// Start from hour 0 and work backwards, assuming we need to fill gap
	// This will be used by analytics code to determine what to warm
	for i := 0; i < 672; i++ { // Max 28 days back
		hourTime := currentHour.Add(-time.Duration(i) * time.Hour)
		hourKey := FormatHourKey(hourTime)
		missingHours = append(missingHours, hourKey)
	}

	return missingHours
}

// GetGapHourKeys calculates hour keys from 0 to a specific hour
func GetGapHourKeys(gapSize int) []string {
	var hourKeys []string
	now := time.Now().UTC()
	currentHour := time.Date(now.Year(), now.Month(), now.Day(), now.Hour(), 0, 0, 0, time.UTC)

	for i := 0; i < gapSize; i++ {
		hourTime := currentHour.Add(-time.Duration(i) * time.Hour)
		hourKey := FormatHourKey(hourTime)
		hourKeys = append(hourKeys, hourKey)
	}

	return hourKeys
}
