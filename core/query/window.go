// Package query answers the questions the CLI's read commands and the MCP
// server ask of the record: which window is meant, which samples settle it, and
// what they add up to. Both go through it, so the two cannot disagree. It
// prints nothing and takes the clock as an argument. The JSON tags are the
// `--json` contract with the GUI.
package query

import (
	"time"

	"github.com/nlink-jp/active-lens/core/aggregate"
)

// ParseDay reads YYYY-MM-DD as the instant that logical day begins. The date is
// read without a zone: where midnight falls in a clock change, reading it in
// one gives an instant of the day before.
func ParseDay(date string, loc *time.Location, dayStartHour int) (time.Time, error) {
	d, err := time.Parse("2006-01-02", date)
	if err != nil {
		return time.Time{}, err
	}
	return aggregate.DayStart(d.Year(), d.Month(), d.Day(), dayStartHour, loc), nil
}

// dayStartFor is the instant the logical day named by date begins. date is
// always a well-formed "YYYY-MM-DD" produced by Dates.
func dayStartFor(date string, loc *time.Location, dayStartHour int) time.Time {
	start, err := ParseDay(date, loc, dayStartHour)
	if err != nil {
		return time.Time{}
	}
	return start
}

// Dates lists every logical day from since's day through until's last
// covered day (until is an exclusive upper bound), inclusive, in loc.
func Dates(since, until time.Time, loc *time.Location, dayStartHour int) []string {
	start := aggregate.LogicalDayStart(since.In(loc), dayStartHour)
	end := aggregate.LogicalDayStart(until.Add(-time.Nanosecond).In(loc), dayStartHour)
	var out []string
	for d := start; !d.After(end); d = aggregate.AddDays(d, 1, dayStartHour) {
		out = append(out, aggregate.LogicalDate(d, dayStartHour))
	}
	return out
}

// LastDays is the window of n logical days ending at now. Pure.
func LastDays(now time.Time, n, dayStartHour int) (since, until time.Time) {
	return aggregate.AddDays(aggregate.LogicalDayStart(now, dayStartHour), -(n - 1), dayStartHour), now
}

// ThisMonth is the window from the start of the first logical day of the
// current month to now. The month is the logical
// day's month, not the wall clock's: at 02:00 on the 1st with day_start_hour 4
// you are still in the last logical day of the previous month, so that month is
// the one reported. Pure; now is injected so the boundary can be tested.
func ThisMonth(now time.Time, dayStartHour int) (since, until time.Time) {
	y, m, _ := aggregate.LogicalDay(now, dayStartHour)
	return aggregate.DayStart(y, m, 1, dayStartHour, now.Location()), now
}

// LastMonth is the whole of the previous month: from the start of its first
// logical day to the start of this month's. "This month" is ThisMonth's, so just
// after midnight on the 1st (before day_start_hour) the month before last is
// the one reported. Pure.
func LastMonth(now time.Time, dayStartHour int) (since, until time.Time) {
	thisMonth, _ := ThisMonth(now, dayStartHour)
	y, m, _ := aggregate.LogicalDay(now, dayStartHour)
	return aggregate.DayStart(y, m-1, 1, dayStartHour, now.Location()), thisMonth
}
