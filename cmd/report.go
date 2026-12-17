package cmd

import (
	"flag"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/nlink-jp/active-lens/core/aggregate"
	"github.com/nlink-jp/active-lens/core/query"
)

// printTimelineHuman writes a compact per-day work log. loc turns the wire's
// unix stamps back into wall-clock dates, so "22:00 → 01:00" can say whose 01:00.
func printTimelineHuman(w io.Writer, tl query.Timeline, loc *time.Location) {
	fmt.Fprintf(w, "Timezone: %s    Range: %s → %s    (%d samples)\n",
		tl.Timezone, tl.Since, tl.Until, tl.SampleCount)
	fmt.Fprintf(w, "Day starts at %02d:00; a session ends after %s away.\n",
		tl.DayStartHour, formatSeconds(tl.SessionGapSeconds))
	// Only the non-default rule is worth a line every run: it changes how every
	// row below reads. The default is what `doctor` is for.
	if tl.DayBoundary == string(aggregate.BoundaryStrict) {
		fmt.Fprintln(w, "day_boundary = strict: a session is cut at the boundary, so each day is")
		fmt.Fprintln(w, "credited exactly the work that fell inside it.")
	}
	for _, d := range tl.Days {
		if !d.HasWork {
			fmt.Fprintf(w, "\n%s   (no work recorded)\n", d.Date)
			continue
		}
		// A session that ran past midnight ends on the following calendar date.
		next := ""
		if time.Unix(d.WorkEndUnix, 0).In(loc).Format("2006-01-02") != d.Date {
			next = " (+1d)"
		}
		fmt.Fprintf(w, "\n%s   %s → %s%s   active %s",
			d.Date, d.WorkStart, d.WorkEnd, next, formatSeconds(d.ActiveSeconds))
		if n := len(d.Sessions); n > 1 {
			fmt.Fprintf(w, "   · %d sessions", n)
		}
		if len(d.Breaks) > 0 {
			var total int64
			for _, b := range d.Breaks {
				total += b.Seconds
			}
			fmt.Fprintf(w, "   · %d break(s) %s", len(d.Breaks), formatSeconds(total))
		}
		// A carried end is a cut, not a real start or finish. Say so on the line
		// that shows it, or the boundary reads as a suspiciously punctual workday.
		if d.CarriedIn {
			fmt.Fprint(w, "   · continues from previous day")
		}
		if d.CarriedOut {
			fmt.Fprint(w, "   · continues into next day")
		}
		fmt.Fprintln(w)
		for _, b := range d.Breaks {
			fmt.Fprintf(w, "    break %s–%s (%s)\n", b.Start, b.End, formatSeconds(b.Seconds))
		}
	}
}

// --- now ------------------------------------------------------------------

// printNowHuman writes the now-session as one short block. window is how far
// back the samples were read, so "no session" can say over what span.
func printNowHuman(w io.Writer, n query.Now, window time.Duration) {
	if n.Session == nil {
		if n.State == "" {
			fmt.Fprintln(w, "No activity recorded yet.")
			fmt.Fprintln(w, "\nIs the daemon running? Try: active-lens status")
		} else {
			// The read may have gone further back than `window` looking for a
			// break, so the line does not name a span it cannot vouch for.
			fmt.Fprintf(w, "No work session in at least the last %dh (currently %s).\n",
				int(window.Hours()), n.State)
		}
		return
	}
	s := n.Session
	state := "closed"
	switch {
	case s.Open && s.Paused:
		state = "paused"
	case s.Open:
		state = "open"
	}
	carried := ""
	if s.CarriedIn {
		carried = "   · began at the day boundary, work was already in progress"
	}
	fmt.Fprintf(w, "Session  %s → %s   (%s)%s\n", s.Start, s.End, state, carried)
	fmt.Fprintf(w, "  active     %s   (operating %s, present %s)\n",
		formatSeconds(s.ActiveSeconds), formatSeconds(s.OperatingSeconds), formatSeconds(s.PresentSeconds))
	if len(s.Breaks) > 0 {
		var total int64
		for _, b := range s.Breaks {
			total += b.Seconds
		}
		fmt.Fprintf(w, "  breaks     %d · %s\n", len(s.Breaks), formatSeconds(total))
		for _, b := range s.Breaks {
			fmt.Fprintf(w, "               %s–%s (%s)\n", b.Start, b.End, formatSeconds(b.Seconds))
		}
	}
	fmt.Fprintf(w, "  today      %s   (%s)\n", formatSeconds(n.Day.ActiveSeconds), n.Day.Date)
	switch {
	case n.Recording:
		fmt.Fprintf(w, "\nCurrently %s · recording\n", n.State)
	case n.State != "":
		fmt.Fprintf(w, "\nNot recording · last sample was %s\n", n.State)
	}
}

// --- status / report ------------------------------------------------------

// statusJSON is the machine-readable form of `status`, consumed by the GUI.
type statusJSON struct {
	DaemonInstalled bool `json:"daemon_installed"`
	DaemonLoaded    bool `json:"daemon_loaded"`
	// DaemonStatusError is set when the daemon's state could not be determined;
	// daemon_loaded is then unknown, not false.
	DaemonStatusError string  `json:"daemon_status_error,omitempty"`
	DaemonLabel       string  `json:"daemon_label"`
	ConfigPath        string  `json:"config_path"`
	DBPath            string  `json:"db_path"`
	IntervalSeconds   int     `json:"interval_seconds"`
	ThresholdSeconds  float64 `json:"threshold_seconds"`
	MaxGapSeconds     int     `json:"max_gap_seconds"`
	DayStartHour      int     `json:"day_start_hour"`
	DayBoundary       string  `json:"day_boundary"`      // "session" | "strict"
	LastSampleUnix    int64   `json:"last_sample_unix"`  // 0 when no samples yet
	LastSampleState   string  `json:"last_sample_state"` // "" when no samples yet
}

// printReportHuman writes a compact human-readable summary.
func printReportHuman(w io.Writer, rep query.Report) {
	fmt.Fprintf(w, "Timezone: %s    Range: %s → %s    (%d samples)\n\n",
		rep.Timezone, rep.Since, rep.Until, rep.SampleCount)
	fmt.Fprintf(w, "Total    %s\n", formatTotalsLine(rep.Total))
	if len(rep.Days) > 0 {
		fmt.Fprintln(w, "\nBy day")
		for _, d := range rep.Days {
			fmt.Fprintf(w, "  %s   %s\n", d.Date, formatTotalsLine(d.Totals))
		}
	}
}

// formatTotalsLine renders one totals row as "operating Xh Ym  present ...  away ...".
func formatTotalsLine(t query.Totals) string {
	return fmt.Sprintf("operating %s   present %s   away %s",
		formatSeconds(t.OperatingSeconds),
		formatSeconds(t.PresentSeconds),
		formatSeconds(t.AwaySeconds))
}

// formatSeconds renders a second count at a resolution that stays legible at any
// scale: seconds under a minute, whole minutes under an hour, else "Xh YYm".
// Sub-minute values show seconds so short sessions and a just-started session
// don't collapse to "0m".
func formatSeconds(sec int64) string {
	if sec < 60 {
		return fmt.Sprintf("%ds", sec)
	}
	mins := (sec + 30) / 60 // round to nearest minute
	if mins < 60 {
		return fmt.Sprintf("%dm", mins)
	}
	return fmt.Sprintf("%dh %02dm", mins/60, mins%60)
}

// resolveRange turns optional YYYY-MM-DD flags into a [since, until] window in
// loc, aligned to logical days. Empty since defaults to 6 logical days before
// today (a 7-day window); empty until defaults to now. An explicit until is
// inclusive (extended to the end of that logical day).
func resolveRange(sinceStr, untilStr string, loc *time.Location, dayStartHour int) (since, until time.Time, err error) {
	now := time.Now().In(loc)
	today := aggregate.LogicalDayStart(now, dayStartHour)

	if sinceStr == "" {
		since = aggregate.AddDays(today, -6, dayStartHour)
	} else {
		d, e := query.ParseDay(sinceStr, loc, dayStartHour)
		if e != nil {
			return since, until, fmt.Errorf("--since: %w", e)
		}
		since = d
	}

	if untilStr == "" {
		until = now
	} else {
		d, e := query.ParseDay(untilStr, loc, dayStartHour)
		if e != nil {
			return since, until, fmt.Errorf("--until: %w", e)
		}
		until = aggregate.AddDays(d, 1, dayStartHour)
	}

	// `until` is the exclusive end. `--until` one day before `--since` makes the
	// two equal: an empty window whose reported end precedes its start, which
	// passed a check that only refused `until` strictly before `since`.
	if !until.After(since) {
		// Name the days as logical days, which is what the flags are: `until`
		// is the exclusive end, and both instants sit at day_start_hour.
		return since, until, fmt.Errorf("--until (%s) is before --since (%s)",
			aggregate.LogicalDate(until.Add(-time.Nanosecond), dayStartHour),
			aggregate.LogicalDate(since, dayStartHour))
	}
	return since, until, nil
}

// resolveLastDays turns --days N into a [since, until] window ending now and
// spanning N logical days, so a consumer never has to reimplement the boundary.
func resolveLastDays(n int, loc *time.Location, dayStartHour int) (since, until time.Time, err error) {
	if n <= 0 {
		return since, until, fmt.Errorf("--days: want positive integer, got %d", n)
	}
	since, until = query.LastDays(time.Now().In(loc), n, dayStartHour)
	return since, until, nil
}

// monthWindow resolves --month / --last-month into a window. ok is false when
// neither is on, and the caller falls back to --days / --since / --until. A
// month flag refuses every other flag that picks the range, the other month
// flag included: silently letting one win would answer a question the user did
// not ask. Pure apart from reading fs; now is injected.
func monthWindow(fs *flag.FlagSet, now time.Time, dayStartHour int) (since, until time.Time, ok bool, err error) {
	on := func(name string) bool {
		f := fs.Lookup(name)
		return f != nil && f.Value.String() == "true"
	}
	var picked string
	switch {
	case on("month") && on("last-month"):
		return since, until, false, fmt.Errorf("--month cannot be combined with --last-month")
	case on("month"):
		picked = "month"
	case on("last-month"):
		picked = "last-month"
	default:
		return since, until, false, nil
	}
	var others []string
	fs.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "since", "until", "days":
			others = append(others, "--"+f.Name)
		}
	})
	if len(others) > 0 {
		return since, until, false, fmt.Errorf("--%s cannot be combined with %s", picked, strings.Join(others, ", "))
	}
	if picked == "month" {
		since, until = query.ThisMonth(now, dayStartHour)
	} else {
		since, until = query.LastMonth(now, dayStartHour)
	}
	return since, until, true, nil
}
