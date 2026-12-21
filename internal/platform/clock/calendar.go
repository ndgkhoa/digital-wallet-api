package clock

import (
	"fmt"
	"time"
)

// Period is the half-open interval [Start, End) in UTC.
type Period struct {
	Start time.Time
	End   time.Time
}

type Calendar struct {
	location *time.Location
}

func NewCalendar(zone string) (Calendar, error) {
	location, err := time.LoadLocation(zone)
	if err != nil {
		return Calendar{}, fmt.Errorf("load business time zone %q: %w", zone, err)
	}
	return Calendar{location: location}, nil
}

func (p Period) Contains(t time.Time) bool {
	return !t.Before(p.Start) && t.Before(p.End)
}

func (c Calendar) Location() *time.Location {
	return c.location
}

func (c Calendar) Day(t time.Time) Period {
	local := t.In(c.location)
	start := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, c.location)
	return Period{Start: start.UTC(), End: start.AddDate(0, 0, 1).UTC()}
}

func (c Calendar) Month(t time.Time) Period {
	local := t.In(c.location)
	start := time.Date(local.Year(), local.Month(), 1, 0, 0, 0, 0, c.location)
	return Period{Start: start.UTC(), End: start.AddDate(0, 1, 0).UTC()}
}
