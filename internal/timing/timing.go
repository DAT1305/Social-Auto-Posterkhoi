package timing

import "time"

func LoadLocation(name string) (*time.Location, error) {
	return time.LoadLocation(name)
}

func NormalizeScheduledAt(raw string, workspaceTZ string, now time.Time) (time.Time, error) {
	parsed, err := time.Parse(time.RFC3339, raw)
	if err != nil {
		return time.Time{}, err
	}

	if parsed.Location() == time.UTC && workspaceTZ != "" {
		if loc, loadErr := time.LoadLocation(workspaceTZ); loadErr == nil {
			parsed = parsed.In(loc)
		}
	}

	minimum := now.Add(5 * time.Minute)
	if parsed.Before(minimum) {
		parsed = minimum
	}

	return parsed.UTC(), nil
}

func SuggestedSlots(now time.Time, tz string, count int) []time.Time {
	loc := time.UTC
	if tz != "" {
		if loaded, err := time.LoadLocation(tz); err == nil {
			loc = loaded
		}
	}

	current := now.In(loc).Add(30 * time.Minute).Truncate(time.Hour)
	if current.Before(now.In(loc)) {
		current = current.Add(time.Hour)
	}

	slots := make([]time.Time, 0, count)
	for i := 0; i < count; i++ {
		slots = append(slots, current.Add(time.Duration(i)*time.Hour).UTC())
	}
	return slots
}
