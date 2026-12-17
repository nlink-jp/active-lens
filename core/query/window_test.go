package query

import (
	"strings"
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
				since, err := ParseDay(date, loc, hour)
				until := start(1, 2+i)
				if err != nil || !since.Equal(start(1, 1+i)) {
					t.Fatalf("%s, day starts %02d:00: %s begins %s, %v", name, hour, date, since, err)
				}
				if got := Dates(since, until, loc, hour); len(got) != 1 || got[0] != date {
					t.Fatalf("%s, day starts %02d:00: %s covers the days %v", name, hour, date, got)
				}
				if got := dayStartFor(date, loc, hour); !got.Equal(since) {
					t.Fatalf("%s, day starts %02d:00: %s is drawn from %s", name, hour, date, got)
				}
			}
			if got := Dates(start(1, 1), start(1, 366), loc, hour); len(got) != 365 {
				t.Errorf("%s, day starts %02d:00: the year has %d days", name, hour, len(got))
			}
			for m := time.January; m <= time.December; m++ {
				for d := 1; d <= 28; d++ {
					now := start(m, d).Add(time.Hour)
					if got, _ := ThisMonth(now, hour); !got.Equal(start(m, 1)) {
						t.Fatalf("%s, day starts %02d:00: at %s this month begins %s", name, hour, now, got)
					}
					if s, u := LastMonth(now, hour); !s.Equal(start(m-1, 1)) || !u.Equal(start(m, 1)) {
						t.Fatalf("%s, day starts %02d:00: at %s last month is %s → %s", name, hour, now, s, u)
					}
					if s, _ := LastDays(now, 7, hour); !s.Equal(start(m, d-6)) {
						t.Fatalf("%s, day starts %02d:00: at %s the last 7 days begin %s", name, hour, now, s)
					}
				}
			}
		}
	}
}

// Asked during the first second of a day, the window covers that day.
func TestWindowInTheFirstSecondOfADay(t *testing.T) {
	now := time.Date(2026, 7, 9, 4, 0, 0, 500_000_000, time.UTC)
	since, until := LastDays(now, 1, 4)
	if got := Dates(since, until, time.UTC, 4); len(got) != 1 || got[0] != "2026-07-09" {
		t.Errorf("days = %v, want 2026-07-09", got)
	}
	if r := BuildReport(nil, since, until, aggregate.Params{DayStartHour: 4}, time.UTC); r.Until != "2026-07-09" {
		t.Errorf("report until %s, want 2026-07-09", r.Until)
	}
	if tl := BuildTimeline(nil, since, until, aggregate.Params{DayStartHour: 4}, time.UTC); tl.Until != "2026-07-09" || len(tl.Days) != 1 {
		t.Errorf("timeline until %s with %d days, want the one day 2026-07-09", tl.Until, len(tl.Days))
	}
}

// The day that starts at 23:00 on the Saturday Greenland skips that hour begins
// at Sunday's midnight. It is still Saturday's.
func TestDates_ADayThatBeginsOnTheNextDate(t *testing.T) {
	loc, err := time.LoadLocation("America/Nuuk")
	if err != nil {
		t.Skip("no tzdata")
	}
	since, _ := ParseDay("2026-03-27", loc, 23)
	until, _ := ParseDay("2026-03-30", loc, 23)
	if got := strings.Join(Dates(since, until, loc, 23), " "); got != "2026-03-27 2026-03-28 2026-03-29" {
		t.Errorf("dates = %s", got)
	}
}
