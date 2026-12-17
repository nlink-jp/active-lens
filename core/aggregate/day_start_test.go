package aggregate

import (
	"testing"
	"time"

	"github.com/nlink-jp/active-lens/core/activity"
)

// Where the clocks go forward over day_start_hour, that day has no such local
// time. It still begins once, at the change, and every calendar date still has
// exactly one logical day.
func TestDayStart_EveryDateBeginsOnce(t *testing.T) {
	for _, name := range []string{"America/New_York", "Europe/Berlin", "America/Santiago",
		"America/Havana", "Australia/Lord_Howe", "Pacific/Chatham", "Asia/Tokyo",
		"America/Nuuk"} { // skips 23:00 to 24:00, so a day that starts at 23 begins on the next date
		loc, err := time.LoadLocation(name)
		if err != nil {
			t.Skip("no tzdata")
		}
		for hour := range 24 {
			prev := DayStart(2025, 12, 31, hour, loc)
			for i := range 366 {
				want := time.Date(2026, 1, 1+i, 0, 0, 0, 0, time.UTC)
				start := DayStart(want.Year(), want.Month(), want.Day(), hour, loc)
				date, before := want.Format("2006-01-02"), want.AddDate(0, 0, -1).Format("2006-01-02")
				if got := LogicalDate(start, hour); got != date {
					t.Fatalf("%s, day starts %02d:00: %s is filed under %s, want %s", name, hour, start, got, date)
				}
				if got := LogicalDate(start.Add(-time.Second), hour); got != before {
					t.Fatalf("%s, day starts %02d:00: the second before %s is filed under %s, want %s", name, hour, start, got, before)
				}
				if got := AddDays(prev, 1, hour); !got.Equal(start) {
					t.Fatalf("%s, day starts %02d:00: the day after %s begins %s, want %s", name, hour, prev, got, start)
				}
				if got := boundaryAfter(prev, hour); !got.Equal(start) {
					t.Fatalf("%s, day starts %02d:00: the boundary after %s is %s, want %s", name, hour, prev, got, start)
				}
				prev = start
			}
		}
	}
}

// Cutting work at the boundaries goes on past such a day.
func TestSessions_StrictPastADayWithoutItsStartHour(t *testing.T) {
	loc, err := time.LoadLocation("America/Santiago") // 2026-09-06 has no 00:00
	if err != nil {
		t.Skip("no tzdata")
	}
	start := time.Date(2026, 9, 5, 12, 0, 0, 0, loc)
	var samples []activity.Sample
	for at := start; !at.After(start.Add(48 * time.Hour)); at = at.Add(time.Minute) {
		samples = append(samples, activity.Sample{TS: at, State: activity.Operating})
	}
	p := Params{MaxGap: 2 * time.Minute, BreakThreshold: 10 * time.Minute, SessionGap: 4 * time.Hour, DayBoundary: BoundaryStrict}
	done := make(chan []Session, 1)
	go func() { done <- Sessions(samples, p, loc) }()
	select {
	case got := <-done:
		if len(got) != 3 || !got[1].Start.Equal(time.Date(2026, 9, 6, 1, 0, 0, 0, loc)) || got[1].Duration() != 23*time.Hour {
			t.Errorf("sessions = %+v, want three, the second 23 hours from the change", got)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Sessions did not return")
	}
}
