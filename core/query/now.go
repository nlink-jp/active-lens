package query

import (
	"time"

	"github.com/nlink-jp/active-lens/core/activity"
	"github.com/nlink-jp/active-lens/core/aggregate"
)

// NowSession is the session containing the most recent active moment.
type NowSession struct {
	Open      bool   `json:"open"`   // now - end < session_gap
	Paused    bool   `json:"paused"` // open, but not active right now
	StartUnix int64  `json:"start_unix"`
	EndUnix   int64  `json:"end_unix"`
	Start     string `json:"start"`
	End       string `json:"end"`
	// CarriedIn means this session begins at a day boundary: work was already
	// under way when the day turned over, which is why the heading can read "0s"
	// with hands on the keyboard. There is no carried_out counterpart — a session
	// the boundary cut is never the current one, since the work continued into
	// the session that opened at that instant.
	CarriedIn        bool    `json:"carried_in"`
	ActiveSeconds    int64   `json:"active_seconds"`
	OperatingSeconds int64   `json:"operating_seconds"`
	PresentSeconds   int64   `json:"present_seconds"`
	Breaks           []Break `json:"breaks"`
}

// NowDay is the logical day the now-session is filed under.
type NowDay struct {
	Date          string `json:"date"`
	ActiveSeconds int64  `json:"active_seconds"`
}

// Now is the `now --json` payload: what the menu bar asks for.
type Now struct {
	State     string      `json:"state"`     // "" when nothing recorded
	Recording bool        `json:"recording"` // a sample landed recently
	Session   *NowSession `json:"session"`   // null when nothing recorded
	Day       NowDay      `json:"day"`
}

// BuildNow derives the now-session from the sample window. Pure: `now` and the
// staleness cutoff are injected so the derivation is fully testable.
//
// The Start of a session that had input is never provisional and an open
// session's End is its last active moment. Elapsed time flips `open` from true
// to false, and (ADR 0003) once an away has lasted a minute the idle before it
// is re-counted: End moves back to where input stopped, and a session that was
// only a display lighting with no input is withdrawn.
func BuildNow(samples []activity.Sample, now time.Time, staleAfter time.Duration, p aggregate.Params, loc *time.Location) Now {
	out := Now{Day: NowDay{Date: aggregate.LogicalDate(now.In(loc), p.DayStartHour)}}

	var last activity.Sample
	for _, s := range samples {
		if s.TS.After(last.TS) {
			last = s
		}
	}
	if !last.TS.IsZero() {
		out.State = string(last.State)
		// A sample stamped after now (the clock was set back) is not evidence
		// that anything is recording.
		age := now.Sub(last.TS)
		out.Recording = age >= 0 && age <= staleAfter
	}

	sessions := aggregate.Sessions(samples, p, loc)
	if len(sessions) == 0 {
		return out
	}
	cur := sessions[len(sessions)-1]

	open := now.Sub(cur.End) < p.SessionGap
	activeNow := out.Recording && (last.State == activity.Operating || last.State == activity.Present)
	out.Session = &NowSession{
		Open:             open,
		Paused:           open && !activeNow,
		StartUnix:        cur.Start.Unix(),
		EndUnix:          cur.End.Unix(),
		Start:            hm(cur.Start, loc),
		End:              hm(cur.End, loc),
		CarriedIn:        cur.CarriedIn,
		ActiveSeconds:    int64(cur.ActiveSeconds()),
		OperatingSeconds: int64(cur.OperatingSeconds),
		PresentSeconds:   int64(cur.PresentSeconds),
		Breaks:           toBreaks(cur.Breaks, loc),
	}

	// The day figure is the logical day the session is filed under — not the day
	// "now" falls in, which differ during an all-nighter.
	date := aggregate.LogicalDate(cur.Start, p.DayStartHour)
	out.Day.Date = date
	for _, s := range sessions {
		if aggregate.LogicalDate(s.Start, p.DayStartHour) == date {
			out.Day.ActiveSeconds += int64(s.ActiveSeconds())
		}
	}
	return out
}
