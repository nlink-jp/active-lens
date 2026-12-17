package mcpserver

import (
	"strings"
	"time"

	"github.com/nlink-jp/mcptool"

	"github.com/nlink-jp/active-lens/core/activity"
	"github.com/nlink-jp/active-lens/core/aggregate"
	"github.com/nlink-jp/active-lens/core/config"
	"github.com/nlink-jp/active-lens/core/query"
	"github.com/nlink-jp/active-lens/core/store"
)

// defaultDays is the length of a period whose start is not given.
const defaultDays = 7

var periods = []string{"today", "this_month", "last_month"}

type periodArgs struct {
	Since  string `json:"since"`
	Until  string `json:"until"`
	Period string `json:"period"`
}

func periodProps() props {
	return props{
		"since":  str("First day, YYYY-MM-DD. Default: 6 days before until, so 7 days in all."),
		"until":  str("Last day, YYYY-MM-DD, included. Default: today. A later day is read as today."),
		"period": oneOf(periods, "A named period, in place of since and until. this_month runs from its 1st through now; last_month is the whole month before."),
	}
}

// window is a period read against the clock and the settings.
type window struct {
	since, until time.Time // until is the exclusive end: now, when the last day is today
	dates        []string
	now          time.Time
}

// windowOf resolves the arguments to logical days, at most maxDays of them.
func windowOf(a periodArgs, cfg config.Config, now time.Time, tool string, maxDays int) (window, error) {
	// Just past now, so that the day is there at the very instant it begins.
	w := window{until: now.Add(time.Nanosecond), now: now}
	hour, loc := cfg.DayStartHour, now.Location()
	today := aggregate.LogicalDayStart(now, hour)
	if a.Period != "" && (a.Since != "" || a.Until != "") {
		return w, invalid("period", "period cannot be combined with since or until; pass one or the other")
	}
	switch a.Period {
	case "":
		last := today
		if a.Until != "" {
			d, err := query.ParseDay(a.Until, loc, hour)
			if err != nil {
				return w, invalid("until", "until is %q; it must be a date, YYYY-MM-DD", a.Until)
			}
			if d.Before(today) {
				last, w.until = d, aggregate.AddDays(d, 1, hour)
			}
		}
		w.since = aggregate.AddDays(last, -(defaultDays - 1), hour)
		if a.Since != "" {
			d, err := query.ParseDay(a.Since, loc, hour)
			if err != nil {
				return w, invalid("since", "since is %q; it must be a date, YYYY-MM-DD", a.Since)
			}
			if d.After(today) {
				return w, invalid("since", "since %s is in the future; today is %s", a.Since, aggregate.LogicalDate(now, hour))
			}
			if d.After(last) {
				return w, invalid("until", "until %s is before since %s", a.Until, a.Since)
			}
			w.since = d
		}
	case "today":
		w.since = today
	case "this_month":
		w.since, _ = query.ThisMonth(now, hour)
	case "last_month":
		w.since, w.until = query.LastMonth(now, hour)
	default:
		return w, invalid("period", "period is %q; it must be one of %s", a.Period, strings.Join(periods, ", "))
	}
	w.dates = query.Dates(w.since, w.until, loc, hour)
	if n := len(w.dates); n > maxDays {
		return w, mcptool.Errorf(CodeRangeTooLarge, "%s to %s is %d days; %s takes at most %d. Ask for it in parts.",
			w.dates[0], w.dates[n-1], n, tool, maxDays).With("days", n).With("max_days", maxDays)
	}
	return w, nil
}

// samples reads what settles the window, and how far the record reaches.
func (w window) samples(r store.Reader, cfg config.Config) (samples []activity.Sample, e extent, capped bool, err error) {
	if e, err = extentOf(r, cfg, w.now); err != nil {
		return nil, e, false, err
	}
	samples, capped, err = query.Samples(r, w.since, w.until, w.now, cfg, w.now.Location())
	return samples, e, capped, err
}

// span is the period as an answer names it.
type span struct {
	Since string `json:"since"` // the first and the last day
	Until string `json:"until"`
	From  string `json:"from"` // the instants they cover
	To    string `json:"to"`
	TZ    string `json:"tz"`
}

func (w window) span() span {
	loc := w.now.Location()
	return span{Since: w.dates[0], Until: w.dates[len(w.dates)-1], From: stamp(w.since, loc), To: stamp(w.until, loc), TZ: loc.String()}
}

// record is how far the record reaches, so that "nothing recorded" does not
// read as "nothing done".
type record struct {
	FirstSampleAt string `json:"first_sample_at"`
	LastSampleAt  string `json:"last_sample_at"`
	Recording     bool   `json:"recording"`
}

func (w window) record(e extent) record {
	loc := w.now.Location()
	return record{FirstSampleAt: stamp(e.first.TS, loc), LastSampleAt: stamp(e.last.TS, loc), Recording: e.recording}
}

// note says what the figures of the window do not cover, "" when nothing.
func (w window) note(e extent, capped bool) string {
	var out []string
	if w.since.Before(e.first.TS) {
		out = append(out, "The record begins at "+stamp(e.first.TS, w.now.Location())+". Before it nothing is known, which is not the same as no activity.")
	}
	if !e.recording && w.until.After(e.last.TS) {
		out = append(out, e.stopped(w.now))
	}
	if capped {
		out = append(out, cappedNote())
	}
	return strings.Join(out, " ")
}
