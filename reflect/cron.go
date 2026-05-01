package reflect

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// matchCron evaluates a simple 5-field cron expression against the given time.
// Fields: minute hour day-of-month month day-of-week
// Supports: *, ranges (1-5), lists (1,3,5), steps (*/5).
func matchCron(expr string, t time.Time) (bool, error) {
	fields := strings.Fields(expr)
	if len(fields) != 5 {
		return false, fmt.Errorf("expected 5 fields, got %d", len(fields))
	}

	minute := t.Minute()
	hour := t.Hour()
	day := t.Day()
	month := int(t.Month())
	weekday := int(t.Weekday()) // Sunday = 0

	matches := []struct {
		field string
		value int
	}{
		{fields[0], minute},
		{fields[1], hour},
		{fields[2], day},
		{fields[3], month},
		{fields[4], weekday},
	}

	for _, m := range matches {
		ok, err := cronFieldMatches(m.field, m.value)
		if err != nil {
			return false, err
		}
		if !ok {
			return false, nil
		}
	}
	return true, nil
}

// cronFieldMatches checks if a single cron field matches the given value.
func cronFieldMatches(field string, value int) (bool, error) {
	// Handle step syntax: */N
	if strings.Contains(field, "/") {
		parts := strings.SplitN(field, "/", 2)
		base := parts[0]
		step, err := strconv.Atoi(parts[1])
		if err != nil || step <= 0 {
			return false, fmt.Errorf("invalid step in %q", field)
		}
		if base == "*" {
			return value%step == 0, nil
		}
		// range/N or value/N
		start, end, err := parseRangeOrValue(base)
		if err != nil {
			return false, err
		}
		if value < start || value > end {
			return false, nil
		}
		return (value-start)%step == 0, nil
	}

	// Handle lists: 1,3,5
	if strings.Contains(field, ",") {
		for _, item := range strings.Split(field, ",") {
			ok, err := cronFieldMatches(item, value)
			if err != nil {
				return false, err
			}
			if ok {
				return true, nil
			}
		}
		return false, nil
	}

	// Handle wildcard
	if field == "*" {
		return true, nil
	}

	// Handle ranges: 1-5
	start, end, err := parseRangeOrValue(field)
	if err != nil {
		return false, err
	}
	return value >= start && value <= end, nil
}

// parseRangeOrValue parses "N" or "N-M" into start, end.
func parseRangeOrValue(s string) (int, int, error) {
	if strings.Contains(s, "-") {
		parts := strings.SplitN(s, "-", 2)
		start, err := strconv.Atoi(parts[0])
		if err != nil {
			return 0, 0, fmt.Errorf("invalid range start in %q", s)
		}
		end, err := strconv.Atoi(parts[1])
		if err != nil {
			return 0, 0, fmt.Errorf("invalid range end in %q", s)
		}
		return start, end, nil
	}
	v, err := strconv.Atoi(s)
	if err != nil {
		return 0, 0, fmt.Errorf("invalid value %q", s)
	}
	return v, v, nil
}
