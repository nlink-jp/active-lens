package query

import (
	"fmt"
	"time"

	"github.com/nlink-jp/active-lens/core/activity"
	"github.com/nlink-jp/active-lens/core/aggregate"
	"github.com/nlink-jp/active-lens/core/config"
)

// Params lifts the derivation knobs out of config. They are applied here, not
// at record time, so the stored history re-derives whenever they change.
func Params(cfg config.Config) aggregate.Params {
	return aggregate.Params{
		MaxGap:         time.Duration(cfg.MaxGapSeconds) * time.Second,
		BreakThreshold: time.Duration(cfg.BreakMinutes) * time.Minute,
		SessionGap:     time.Duration(cfg.SessionGapMinutes) * time.Minute,
		DayStartHour:   cfg.DayStartHour,
		DayBoundary:    aggregate.DayBoundary(cfg.DayBoundary),
		IdleBeforeAway: time.Duration(cfg.IdleBeforeAwayMinutes) * time.Minute,
		BriefVisit:     time.Duration(cfg.BriefVisitMinutes) * time.Minute,
	}
}

// StaleAfter is how long a sample drought means recording has stopped.
func StaleAfter(cfg config.Config) time.Duration {
	if d := time.Duration(cfg.IntervalSeconds*4) * time.Second; d > time.Minute {
		return d
	}
	return time.Minute
}

// Lookback is the first step back before a window, and the one reported to the
// user. A single session is bounded at 48h by the day-boundary cut and the
// absence that opens one is at most a session_gap longer, so this contains the
// session the window's first instant belongs to — but not the *chain* of
// sessions a Mac kept awake produces, each cut at a boundary and the next
// beginning there. `Samples` widens the read until it reaches a real break;
// see `aggregate.StartsAfterABreak`.
//
// Without any lookback, the oldest day of a `--days N` window is derived from a
// stream that begins exactly at its boundary: work already under way looks like
// work that started there, and the day loses the carried_in that says otherwise.
func Lookback(cfg config.Config) time.Duration {
	return 48*time.Hour + time.Duration(cfg.SessionGapMinutes)*time.Minute
}

// MaxLookback caps how far `Samples` will read back when the machine has been
// awake without a break. Two weeks of chained sessions is already far past
// anything seen; beyond it the derivation is the best the cap allows, and
// `Samples` reports capped so the caller can say so (CappedNote).
const MaxLookback = 14 * 24 * time.Hour

// CappedNote says what a capped read means for the figures: what is derived
// then depends on where the read stopped.
var CappedNote = fmt.Sprintf("this Mac has been awake without a break for longer than %s, "+
	"so the derivation starts from that point and may differ from a longer view", MaxLookback)

// Samples reads [since-Lookback, until+Lookback], widens the read backwards
// until the stream begins after a break, and returns it with one neighbour
// sample outside each end (see withNeighbours; the one in front has
// its state rewritten to away). The aim is that what is derived for the window
// is what the whole record would give, wherever the read started or stopped.
//
// The read runs past `until` because a session is filed, whole, under the day it
// started in: stopping at `until` cut a session still running there, so a day's
// end and active time depended on the `--until` it was asked with (measured: one
// day read 8.9 h asked for alone and 18.6 h asked for with the two days after).
// It also gives the rules that look at what follows a span (ADR 0003, 0004) the
// away after it. `Lookback` is long enough ahead for the same reason it is
// behind: a session is cut at 48 h and the absence that ends one is a
// session_gap, so any session begun before `until` ends inside it. With `until`
// at now there is nothing ahead to read and nothing changes. The read is always
// held to the present — also when `until` lies after now, as it does for
// `--until <today>` — so a sample stamped in the future (the clock was set back)
// cannot put a session's end ahead of now.
//
// Widening stops, uncapped, once a wider read finds nothing earlier: the stream
// then begins at the first sample ever recorded (or after a silence longer than
// the step), and no read can find a break before it. Without this a database
// whose first sample is activity — a fresh install — reported "awake without a
// break for 336h" on every call, after seven queries.
func Samples(st Source, since, until, now time.Time,
	cfg config.Config, loc *time.Location) (samples []activity.Sample, capped bool, err error) {
	p := Params(cfg)
	back := Lookback(cfg)
	end := until.Add(Lookback(cfg))
	if end.After(now) {
		end = now
	}
	var earliest time.Time
	for first := true; ; first = false {
		samples, err := st.Query(since.Add(-back), end)
		if err != nil {
			return nil, false, err
		}
		capped, done := false, aggregate.StartsAfterABreak(samples, p, loc)
		if !done {
			head := earliestSample(samples)
			switch {
			case !first && head.Equal(earliest):
				done = true
			case back >= MaxLookback:
				capped, done = true, true
			}
			earliest = head
		}
		if done {
			samples, err = withNeighbours(st, samples, since.Add(-back), end, now)
			return samples, capped, err
		}
		back += 48 * time.Hour
		if back > MaxLookback {
			back = MaxLookback
		}
	}
}

// withNeighbours adds the sample just before the read and the one just after
// it. A read covers a fixed span either side of the window; a recording gap
// longer than that — the machine off for a week — left a window inside the gap
// with no sample in reach, so nothing in it was counted, while the same day
// asked for with a wider window was counted as away. With its two neighbours
// the gap is an interval between two samples like any other, and the
// attribution turns it into away. Before the first sample ever and after the
// last there is no neighbour, and nothing is counted there.
//
// What this changes in the work log is what the bare read got wrong, and each
// change is toward what the whole record gives. A read that ends inside a
// silence now sees the away after its last sample, so that sample is credited
// its max_gap and the rules that look at "the away after" apply to the tail. A
// read whose head follows a long silence now sees the away before its first
// run, so a brief first touch is a visit rather than "a run at the head, left
// alone". With `until` at now there is no sample behind, and a record without
// such silences reads exactly as before.
//
// The sample in front is added as a marker of where the record resumes from,
// in the away state whatever it recorded: its own state would be credited for
// up to max_gap, a sliver of activity at least 48 h before the window that
// `now` would show as the last session when nothing has been done since. As
// away it opens no session. The sample behind has no interval after it.
func withNeighbours(st Source, samples []activity.Sample, from, to, now time.Time) ([]activity.Sample, error) {
	after, ok, err := st.FirstAfter(to)
	if err != nil {
		return nil, err
	}
	if ok && !after.TS.After(now) {
		samples = append(samples, after)
	}
	// The marker is only an end for an interval to start from. With nothing
	// after it there is no interval, and standing alone it would be the latest
	// sample `now` reports the state of — an "away" that was never recorded.
	if len(samples) == 0 {
		return samples, nil
	}
	before, ok, err := st.LastBefore(from)
	if err != nil {
		return nil, err
	}
	if ok {
		marker := activity.Sample{TS: before.TS, State: activity.Away}
		samples = append([]activity.Sample{marker}, samples...)
	}
	return samples, nil
}

// earliestSample is the timestamp of the oldest sample, or zero for none.
func earliestSample(samples []activity.Sample) time.Time {
	var out time.Time
	for _, s := range samples {
		if out.IsZero() || s.TS.Before(out) {
			out = s.TS
		}
	}
	return out
}

// Source is the part of the store a read needs, so the widening can be tested
// without a database.
type Source interface {
	Query(since, until time.Time) ([]activity.Sample, error)
	LastBefore(t time.Time) (activity.Sample, bool, error)
	FirstAfter(t time.Time) (activity.Sample, bool, error)
}
