package cmd

import (
	"testing"
	"time"

	"github.com/nlink-jp/active-lens/core/aggregate"
)

// A date given to --since and --until is that date's logical day, also where
// the clocks skip its midnight or its start hour.
func TestResolveRange_OnClockChanges(t *testing.T) {
	for _, name := range []string{"America/New_York", "Europe/Berlin", "America/Santiago", "Asia/Tokyo"} {
		loc, err := time.LoadLocation(name)
		if err != nil {
			t.Skip("no tzdata")
		}
		for hour := range 5 {
			for i := range 365 {
				date := time.Date(2026, 1, 1+i, 0, 0, 0, 0, time.UTC).Format("2006-01-02")
				since, until, err := resolveRange(date, date, loc, hour)
				if err != nil || !since.Equal(aggregate.DayStart(2026, 1, 1+i, hour, loc)) || !until.Equal(aggregate.DayStart(2026, 1, 2+i, hour, loc)) {
					t.Fatalf("%s, day starts %02d:00: %s reads %s → %s, %v", name, hour, date, since, until, err)
				}
			}
		}
	}
}
