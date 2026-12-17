package query

import (
	"time"

	"github.com/nlink-jp/active-lens/core/activity"
	"github.com/nlink-jp/active-lens/core/aggregate"
)

// Segment is one contiguous state span in a day's timeline.
type Segment struct {
	StartUnix int64  `json:"start_unix"`
	EndUnix   int64  `json:"end_unix"`
	Start     string `json:"start"` // "HH:MM" local
	End       string `json:"end"`
	State     string `json:"state"`
}

// Break is an away span counted as a work break.
type Break struct {
	StartUnix int64  `json:"start_unix"`
	EndUnix   int64  `json:"end_unix"`
	Start     string `json:"start"`
	End       string `json:"end"`
	Seconds   int64  `json:"seconds"`
}

// Block is a session's coarse structure — the unit a pointer can hit. Raw
// segments alternate every few minutes and are sub-pixel on a day column.
type Block struct {
	Kind             string `json:"kind"` // "work" | "break"
	StartUnix        int64  `json:"start_unix"`
	EndUnix          int64  `json:"end_unix"`
	Start            string `json:"start"`
	End              string `json:"end"`
	Seconds          int64  `json:"seconds"`
	OperatingSeconds int64  `json:"operating_seconds"` // 0 for a break block
	PresentSeconds   int64  `json:"present_seconds"`
}

// Session is one unbroken stretch of work. Under day_boundary "session" it
// is never split at a day boundary; under "strict" a boundary ends it, and the
// carried flags say which of its ends is a cut rather than a real one.
type Session struct {
	StartUnix        int64   `json:"start_unix"`
	EndUnix          int64   `json:"end_unix"`
	Start            string  `json:"start"`
	End              string  `json:"end"`
	CarriedIn        bool    `json:"carried_in"`  // start is a boundary cut
	CarriedOut       bool    `json:"carried_out"` // end is a boundary cut
	OperatingSeconds int64   `json:"operating_seconds"`
	PresentSeconds   int64   `json:"present_seconds"`
	ActiveSeconds    int64   `json:"active_seconds"`
	Breaks           []Break `json:"breaks"`
}

// DayTimeline is one logical day's spans plus the derived work markers.
type DayTimeline struct {
	Date             string    `json:"date"`
	DayStartUnix     int64     `json:"day_start_unix"` // origin for chart offsets
	HasWork          bool      `json:"has_work"`
	WorkStartUnix    int64     `json:"work_start_unix"` // 0 when no work
	WorkEndUnix      int64     `json:"work_end_unix"`   // may exceed day_start+86400
	WorkStart        string    `json:"work_start"`      // "HH:MM" or ""
	WorkEnd          string    `json:"work_end"`
	CarriedIn        bool      `json:"carried_in"`  // work_start is this day's boundary
	CarriedOut       bool      `json:"carried_out"` // work ran past the next boundary
	OperatingSeconds int64     `json:"operating_seconds"`
	PresentSeconds   int64     `json:"present_seconds"`
	ActiveSeconds    int64     `json:"active_seconds"` // operating + present
	SpanSeconds      int64     `json:"span_seconds"`   // work_end - work_start
	Sessions         []Session `json:"sessions"`
	Segments         []Segment `json:"segments"`
	Blocks           []Block   `json:"blocks"`
	Breaks           []Break   `json:"breaks"`
}

// Timeline is the `timeline --json` payload the GUI renders.
type Timeline struct {
	Since                 string        `json:"since"`
	Until                 string        `json:"until"`
	Timezone              string        `json:"timezone"`
	SampleCount           int           `json:"sample_count"`
	BreakThresholdSeconds int64         `json:"break_threshold_seconds"`
	SessionGapSeconds     int64         `json:"session_gap_seconds"`
	IdleBeforeAwaySeconds int64         `json:"idle_before_away_seconds"` // 0 = rule off (ADR 0003)
	BriefVisitSeconds     int64         `json:"brief_visit_seconds"`      // 0 = rule off (ADR 0004)
	DayStartHour          int           `json:"day_start_hour"`
	DayBoundary           string        `json:"day_boundary"` // "session" | "strict"
	Days                  []DayTimeline `json:"days"`
}

// BuildTimeline aggregates samples into per-logical-day timelines. Pure. The day
// series is DENSE: every logical day in [since, until] appears, with days that
// have no activity emitted as empty entries (has_work=false) so the caller can
// render a continuous calendar rather than only the days that happened to have
// data.
func BuildTimeline(samples []activity.Sample, since, until time.Time, p aggregate.Params, loc *time.Location) Timeline {
	days := aggregate.Timeline(samples, p, loc)
	byDate := make(map[string]aggregate.DayTimeline, len(days))
	for _, d := range days {
		byDate[d.Date] = d
	}

	dates := Dates(since, until, loc, p.DayStartHour)
	tl := Timeline{
		Since:                 aggregate.LogicalDate(since, p.DayStartHour),
		Until:                 aggregate.LogicalDate(until.Add(-time.Nanosecond), p.DayStartHour),
		Timezone:              loc.String(),
		SampleCount:           countInRange(samples, since, until),
		BreakThresholdSeconds: int64(p.BreakThreshold.Seconds()),
		SessionGapSeconds:     int64(p.SessionGap.Seconds()),
		IdleBeforeAwaySeconds: int64(p.IdleBeforeAway.Seconds()),
		BriefVisitSeconds:     int64(p.BriefVisit.Seconds()),
		DayStartHour:          p.DayStartHour,
		DayBoundary:           string(p.Boundary()),
		Days:                  make([]DayTimeline, 0, len(dates)),
	}
	for _, date := range dates {
		if d, ok := byDate[date]; ok {
			tl.Days = append(tl.Days, toDayTimeline(d, loc))
		} else {
			tl.Days = append(tl.Days, emptyDayTimeline(date, loc, p.DayStartHour))
		}
	}
	return tl
}

// countInRange counts the samples inside [since, until). The stream handed to
// BuildTimeline starts before the window so sessions derive correctly, but the
// published count means what it always did: samples in the range asked for.
func countInRange(samples []activity.Sample, since, until time.Time) int {
	n := 0
	for _, s := range samples {
		if !s.TS.Before(since) && s.TS.Before(until) {
			n++
		}
	}
	return n
}

// hm renders a wall-clock "HH:MM" in loc.
func hm(t time.Time, loc *time.Location) string { return t.In(loc).Format("15:04") }

func toBreaks(bs []aggregate.WorkBreak, loc *time.Location) []Break {
	out := make([]Break, 0, len(bs))
	for _, b := range bs {
		out = append(out, Break{
			StartUnix: b.Start.Unix(), EndUnix: b.End.Unix(),
			Start: hm(b.Start, loc), End: hm(b.End, loc), Seconds: int64(b.Duration().Seconds()),
		})
	}
	return out
}

// toDayTimeline converts an aggregated logical day into its wire form.
func toDayTimeline(d aggregate.DayTimeline, loc *time.Location) DayTimeline {
	jd := DayTimeline{
		Date:             d.Date,
		DayStartUnix:     d.DayStart.Unix(),
		HasWork:          d.HasWork,
		OperatingSeconds: int64(d.OperatingSeconds),
		PresentSeconds:   int64(d.PresentSeconds),
		ActiveSeconds:    int64(d.ActiveSeconds()),
		SpanSeconds:      int64(d.SpanSeconds()),
		CarriedIn:        d.CarriedIn,
		CarriedOut:       d.CarriedOut,
		Sessions:         []Session{},
		Segments:         []Segment{},
		Blocks:           []Block{},
		Breaks:           toBreaks(d.Breaks, loc),
	}
	if d.HasWork {
		jd.WorkStartUnix = d.WorkStart.Unix()
		jd.WorkEndUnix = d.WorkEnd.Unix()
		jd.WorkStart = hm(d.WorkStart, loc)
		jd.WorkEnd = hm(d.WorkEnd, loc)
	}
	for _, s := range d.Sessions {
		jd.Sessions = append(jd.Sessions, Session{
			StartUnix: s.Start.Unix(), EndUnix: s.End.Unix(),
			Start: hm(s.Start, loc), End: hm(s.End, loc),
			CarriedIn:        s.CarriedIn,
			CarriedOut:       s.CarriedOut,
			OperatingSeconds: int64(s.OperatingSeconds),
			PresentSeconds:   int64(s.PresentSeconds),
			ActiveSeconds:    int64(s.ActiveSeconds()),
			Breaks:           toBreaks(s.Breaks, loc),
		})
	}
	for _, s := range d.Segments {
		jd.Segments = append(jd.Segments, Segment{
			StartUnix: s.Start.Unix(), EndUnix: s.End.Unix(),
			Start: hm(s.Start, loc), End: hm(s.End, loc), State: string(s.State),
		})
	}
	for _, b := range d.Blocks {
		jd.Blocks = append(jd.Blocks, Block{
			Kind:      string(b.Kind),
			StartUnix: b.Start.Unix(), EndUnix: b.End.Unix(),
			Start: hm(b.Start, loc), End: hm(b.End, loc),
			Seconds:          int64(b.Duration().Seconds()),
			OperatingSeconds: int64(b.OperatingSeconds),
			PresentSeconds:   int64(b.PresentSeconds),
		})
	}
	return jd
}

// emptyDayTimeline is a placeholder for a logical day with no activity.
func emptyDayTimeline(date string, loc *time.Location, dayStartHour int) DayTimeline {
	return DayTimeline{
		Date:         date,
		DayStartUnix: dayStartFor(date, loc, dayStartHour).Unix(),
		HasWork:      false,
		Sessions:     []Session{},
		Segments:     []Segment{},
		Blocks:       []Block{},
		Breaks:       []Break{},
	}
}
