package query

import (
	"time"

	"github.com/nlink-jp/active-lens/core/activity"
	"github.com/nlink-jp/active-lens/core/aggregate"
)

// Totals is the wire form of aggregate.Totals (integer seconds).
type Totals struct {
	OperatingSeconds int64 `json:"operating_seconds"`
	PresentSeconds   int64 `json:"present_seconds"`
	AwaySeconds      int64 `json:"away_seconds"`
}

// Day is one logical day's totals.
type Day struct {
	Date   string `json:"date"`
	Totals Totals `json:"totals"`
}

// Report is the full report payload the GUI consumes via `--json`.
type Report struct {
	Since       string   `json:"since"`
	Until       string   `json:"until"`
	Timezone    string   `json:"timezone"`
	SampleCount int      `json:"sample_count"`
	Total       Totals   `json:"total"`
	Days        []Day    `json:"days"`
	HourOfDay   []Totals `json:"hour_of_day"` // exactly 24 entries, index = local hour
}

func toTotals(t aggregate.Totals) Totals {
	return Totals{
		OperatingSeconds: int64(t.Operating.Seconds()),
		PresentSeconds:   int64(t.Present.Seconds()),
		AwaySeconds:      int64(t.Away.Seconds()),
	}
}

// BuildReport aggregates the window [since, until) into the report payload.
// samples may — and from the commands do — reach beyond the window on both
// sides, so the segments at its edges are derived with their surroundings.
// Pure: no I/O, deterministic for given inputs. Day buckets are logical days.
func BuildReport(samples []activity.Sample, since, until time.Time, p aggregate.Params, loc *time.Location) Report {
	dayStartHour := p.DayStartHour
	// The same segment list `timeline` derives from these samples, cut down to
	// the window: the two commands cannot then disagree about an instant, and
	// every second of the window that the record covers is counted (ADR 0005).
	segs := aggregate.Clip(aggregate.Segments(samples, p, loc), since, until)
	total := aggregate.RangeOf(segs, loc)
	days := aggregate.ByDayOf(segs, loc, dayStartHour)
	hod := aggregate.ByHourOfDayOf(segs, loc)

	rep := Report{
		Since:       aggregate.LogicalDate(since.In(loc), dayStartHour),
		Until:       aggregate.LogicalDate(until.Add(-time.Nanosecond).In(loc), dayStartHour),
		Timezone:    loc.String(),
		SampleCount: countInRange(samples, since, until),
		Total:       toTotals(total),
		Days:        make([]Day, 0, len(days)),
		HourOfDay:   make([]Totals, 24),
	}
	for _, d := range days {
		rep.Days = append(rep.Days, Day{Date: d.Date, Totals: toTotals(d.Totals)})
	}
	for h := range 24 {
		rep.HourOfDay[h] = toTotals(hod[h])
	}
	return rep
}
