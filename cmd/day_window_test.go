package cmd

import (
	"testing"
	"time"

	"github.com/nlink-jp/active-lens/core/aggregate"
)

// A date asked for is that date's logical day and no other, also on the days
// and at the hours the clocks change.
func TestWindowsOnClockChanges(t *testing.T) {
	for _, name := range []string{"America/New_York", "Europe/Berlin", "America/Santiago", "America/Havana", "Asia/Tokyo"} {
		loc, err := time.LoadLocation(name)
		if err != nil {
			t.Skip("no tzdata")
		}
		for hour := range 5 {
			start := func(m time.Month, d int) time.Time { return aggregate.DayStart(2026, m, d, hour, loc) }
			for i := range 365 {
				date := time.Date(2026, 1, 1+i, 0, 0, 0, 0, time.UTC).Format("2006-01-02")
				since, until, err := resolveRange(date, date, loc, hour)
				if err != nil || !since.Equal(start(1, 1+i)) || !until.Equal(start(1, 2+i)) {
					t.Fatalf("%s, day starts %02d:00: %s reads %s → %s, %v", name, hour, date, since, until, err)
				}
				if got := logicalDates(since, until, loc, hour); len(got) != 1 || got[0] != date {
					t.Fatalf("%s, day starts %02d:00: %s covers the days %v", name, hour, date, got)
				}
				if got := dayStartFor(date, loc, hour); !got.Equal(since) {
					t.Fatalf("%s, day starts %02d:00: %s is drawn from %s", name, hour, date, got)
				}
			}
			since, until, _ := resolveRange("2026-01-01", "2026-12-31", loc, hour)
			if got := logicalDates(since, until, loc, hour); len(got) != 365 {
				t.Errorf("%s, day starts %02d:00: the year has %d days", name, hour, len(got))
			}
			for m := time.January; m <= time.December; m++ {
				for d := 1; d <= 28; d++ {
					now := start(m, d).Add(time.Hour)
					if got, _ := resolveThisMonth(now, hour); !got.Equal(start(m, 1)) {
						t.Fatalf("%s, day starts %02d:00: at %s this month begins %s", name, hour, now, got)
					}
					if s, u := resolveLastMonth(now, hour); !s.Equal(start(m-1, 1)) || !u.Equal(start(m, 1)) {
						t.Fatalf("%s, day starts %02d:00: at %s last month is %s → %s", name, hour, now, s, u)
					}
					if s, _ := resolveLastDaysAt(now, 7, hour); !s.Equal(start(m, d-6)) {
						t.Fatalf("%s, day starts %02d:00: at %s the last 7 days begin %s", name, hour, now, s)
					}
				}
			}
		}
	}
}
