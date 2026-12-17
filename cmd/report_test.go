package cmd

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"strings"
	"testing"
	"time"

	"github.com/nlink-jp/active-lens/core/activity"
	"github.com/nlink-jp/active-lens/core/aggregate"
	"github.com/nlink-jp/active-lens/core/config"
	"github.com/nlink-jp/active-lens/core/platform"
	"github.com/nlink-jp/active-lens/core/query"
)

// testParams mirrors the shipped defaults: 10-minute breaks, a 4-hour session
// gap, and a logical day starting at 04:00.
func testParams(maxGap time.Duration) aggregate.Params {
	return aggregate.Params{
		MaxGap:         maxGap,
		BreakThreshold: 10 * time.Minute,
		SessionGap:     4 * time.Hour,
		DayStartHour:   4,
	}
}

func TestFormatSeconds(t *testing.T) {
	cases := map[int64]string{
		0:    "0s",
		20:   "20s", // sub-minute values show seconds, not "0m"
		59:   "59s",
		90:   "2m", // 1m30s rounds to 2m
		600:  "10m",
		3599: "1h 00m", // rounds up cleanly to an hour, not "60m"
		3600: "1h 00m",
		9000: "2h 30m",
		3661: "1h 01m",
	}
	for sec, want := range cases {
		if got := formatSeconds(sec); got != want {
			t.Errorf("formatSeconds(%d) = %q, want %q", sec, got, want)
		}
	}
}

func TestResolveRange_Defaults(t *testing.T) {
	loc := time.UTC
	since, until, err := resolveRange("", "", loc, 4)
	if err != nil {
		t.Fatalf("resolveRange: %v", err)
	}
	// Default window is 7 logical days (today + 6 prior).
	if d := until.Sub(since); d < 6*24*time.Hour || d > 7*24*time.Hour {
		t.Errorf("default window = %v, want ~7 days", d)
	}
	if since.Hour() != 4 {
		t.Errorf("since = %v, want it aligned to the 04:00 boundary", since)
	}
}

func TestResolveRange_ExplicitAlignsToLogicalDay(t *testing.T) {
	loc := time.UTC
	since, until, err := resolveRange("2026-07-01", "2026-07-03", loc, 4)
	if err != nil {
		t.Fatalf("resolveRange: %v", err)
	}
	if since.Format("2006-01-02 15:04") != "2026-07-01 04:00" {
		t.Errorf("since = %v, want 2026-07-01 04:00", since)
	}
	// Inclusive end: until is the start of the logical day after 07-03.
	if until.Format("2006-01-02 15:04") != "2026-07-04 04:00" {
		t.Errorf("until = %v, want 2026-07-04 04:00", until)
	}
}

func TestResolveRange_Errors(t *testing.T) {
	loc := time.UTC
	if _, _, err := resolveRange("not-a-date", "", loc, 4); err == nil {
		t.Error("bad --since should error")
	}
	if _, _, err := resolveRange("2026-07-10", "2026-07-01", loc, 4); err == nil {
		t.Error("until before since should error")
	}
}

func TestResolveLastDays(t *testing.T) {
	loc := time.UTC
	since, until, err := resolveLastDays(7, loc, 4)
	if err != nil {
		t.Fatalf("resolveLastDays: %v", err)
	}
	if since.Hour() != 4 {
		t.Errorf("since = %v, want it aligned to the 04:00 boundary", since)
	}
	if d := until.Sub(since); d < 6*24*time.Hour || d > 7*24*time.Hour {
		t.Errorf("window = %v, want ~7 days", d)
	}
	if _, _, err := resolveLastDays(0, loc, 4); err == nil {
		t.Error("--days 0 should error")
	}
}

func TestMonthWindow(t *testing.T) {
	now := time.Date(2026, 11, 19, 10, 0, 0, 0, time.UTC)
	cases := []struct {
		args      []string
		wantOK    bool
		wantSince string // when wantOK
		wantErr   string // "" = no error
	}{
		{[]string{}, false, "", ""},
		{[]string{"--days", "7"}, false, "", ""},
		{[]string{"--month"}, true, "2026-11-01", ""},
		{[]string{"--month", "--json"}, true, "2026-11-01", ""},
		{[]string{"--last-month"}, true, "2026-10-01", ""},
		{[]string{"--month=false", "--days", "7"}, false, "", ""},
		{[]string{"--month", "--days", "7"}, false, "", "--days"},
		{[]string{"--month", "--since", "2026-11-01"}, false, "", "--since"},
		{[]string{"--until", "2026-11-05", "--month"}, false, "", "--until"},
		{[]string{"--last-month", "--since", "2026-10-01"}, false, "", "--last-month cannot be combined with --since"},
		{[]string{"--month", "--last-month"}, false, "", "--last-month"},
	}
	for _, c := range cases {
		fs := flag.NewFlagSet("timeline", flag.ContinueOnError)
		fs.String("since", "", "")
		fs.String("until", "", "")
		fs.Int("days", 0, "")
		fs.Bool("month", false, "")
		fs.Bool("last-month", false, "")
		fs.Bool("json", false, "")
		if err := fs.Parse(c.args); err != nil {
			t.Fatalf("%v: parse: %v", c.args, err)
		}
		since, _, ok, err := monthWindow(fs, now, 4)
		switch {
		case c.wantErr == "" && err != nil:
			t.Errorf("%v: unexpected error %v", c.args, err)
		case c.wantErr != "" && (err == nil || !strings.Contains(err.Error(), c.wantErr)):
			t.Errorf("%v: error = %v, want one naming %s", c.args, err, c.wantErr)
		case ok != c.wantOK:
			t.Errorf("%v: ok = %v, want %v", c.args, ok, c.wantOK)
		case ok && since.Format("2006-01-02") != c.wantSince:
			t.Errorf("%v: since = %v, want %s", c.args, since, c.wantSince)
		}
	}
}

func TestPrintTimelineHuman_MarksNextDayEnd(t *testing.T) {
	loc := time.UTC
	since := time.Date(2026, 7, 9, 4, 0, 0, 0, loc)
	until := time.Date(2026, 7, 10, 4, 0, 0, 0, loc)
	var samples []activity.Sample
	for ts := time.Date(2026, 7, 9, 22, 0, 0, 0, loc); !ts.After(time.Date(2026, 7, 10, 1, 0, 0, 0, loc)); ts = ts.Add(time.Minute) {
		samples = append(samples, activity.Sample{TS: ts, State: activity.Operating})
	}
	tl := query.BuildTimeline(samples, since, until, testParams(2*time.Minute), loc)

	var buf bytes.Buffer
	printTimelineHuman(&buf, tl, loc)
	out := buf.String()
	for _, must := range []string{"2026-07-09", "22:00 → 01:00 (+1d)", "Day starts at 04:00"} {
		if !strings.Contains(out, must) {
			t.Errorf("output missing %q:\n%s", must, out)
		}
	}
}

func TestPrintReportHuman(t *testing.T) {
	loc := time.UTC
	base := time.Date(2026, 7, 9, 10, 0, 0, 0, loc)
	samples := []activity.Sample{
		{TS: base, State: activity.Operating},
		{TS: base.Add(time.Hour), State: activity.Operating},
	}
	rep := query.BuildReport(samples, base, base.Add(2*time.Hour), aggregate.Params{MaxGap: 2 * time.Hour, DayStartHour: 4}, loc)
	var buf bytes.Buffer
	printReportHuman(&buf, rep)
	out := buf.String()
	for _, must := range []string{"Timezone:", "Total", "operating 1h 00m", "By day", "2026-07-09"} {
		if !strings.Contains(out, must) {
			t.Errorf("output missing %q:\n%s", must, out)
		}
	}
}

// workSamples fills [from, to] with one-minute samples in the given state.
func workSamples(from, to time.Time, state activity.State) []activity.Sample {
	var out []activity.Sample
	for ts := from; !ts.After(to); ts = ts.Add(time.Minute) {
		out = append(out, activity.Sample{TS: ts, State: state})
	}
	return out
}

// testParamsStrict is the shipped default with the workplace boundary: a day
// that starts at 05:00 and ends the session running across it.
func testParamsStrict(maxGap time.Duration) aggregate.Params {
	p := testParams(maxGap)
	p.DayStartHour = 5
	p.DayBoundary = aggregate.BoundaryStrict
	return p
}

func TestPrintTimelineHuman_SaysWhichRuleAndWhereItCut(t *testing.T) {
	loc := time.UTC
	since := time.Date(2026, 7, 9, 5, 0, 0, 0, loc)
	until := time.Date(2026, 7, 11, 5, 0, 0, 0, loc)
	samples := workSamples(
		time.Date(2026, 7, 9, 22, 0, 0, 0, loc),
		time.Date(2026, 7, 10, 10, 0, 0, 0, loc), activity.Operating)

	var buf bytes.Buffer
	printTimelineHuman(&buf, query.BuildTimeline(samples, since, until, testParamsStrict(2*time.Minute), loc), loc)
	out := buf.String()
	for _, must := range []string{
		"Day starts at 05:00",
		"day_boundary = strict",
		"continues into next day",
		"continues from previous day",
	} {
		if !strings.Contains(out, must) {
			t.Errorf("output missing %q:\n%s", must, out)
		}
	}
}

func TestPrintTimelineHuman_DefaultRuleAddsNoBanner(t *testing.T) {
	// The default attribution is not news, and a line printed on every run is a
	// line nobody reads. `doctor` answers "which rule am I on" on demand.
	loc := time.UTC
	since := time.Date(2026, 7, 9, 4, 0, 0, 0, loc)
	until := time.Date(2026, 7, 10, 4, 0, 0, 0, loc)
	samples := workSamples(
		time.Date(2026, 7, 9, 22, 0, 0, 0, loc),
		time.Date(2026, 7, 10, 1, 0, 0, 0, loc), activity.Operating)

	var buf bytes.Buffer
	printTimelineHuman(&buf, query.BuildTimeline(samples, since, until, testParams(2*time.Minute), loc), loc)
	if out := buf.String(); strings.Contains(out, "day_boundary") {
		t.Errorf("default run should say nothing about the rule:\n%s", out)
	}
}

func TestPrintNowHuman_SaysWhenTheSessionBeganAtTheBoundary(t *testing.T) {
	loc := time.UTC
	start := time.Date(2026, 7, 9, 22, 0, 0, 0, loc)
	last := time.Date(2026, 7, 10, 5, 30, 0, 0, loc)
	n := query.BuildNow(workSamples(start, last, activity.Operating), last.Add(30*time.Second),
		time.Minute, testParamsStrict(2*time.Minute), loc)

	var buf bytes.Buffer
	printNowHuman(&buf, n, 72*time.Hour)
	out := buf.String()
	if !strings.Contains(out, "began at the day boundary") {
		t.Errorf("a 30m heading after a night's work needs its reason:\n%s", out)
	}

	// The ordinary case says nothing extra.
	plain := query.BuildNow(workSamples(start, last, activity.Operating), last.Add(30*time.Second),
		time.Minute, testParams(2*time.Minute), loc)
	buf.Reset()
	printNowHuman(&buf, plain, 72*time.Hour)
	if strings.Contains(buf.String(), "day boundary") {
		t.Errorf("default rule cut nothing, so nothing to explain:\n%s", buf.String())
	}
}

func TestEmitStatusJSON_PublishesTheWorkDayRule(t *testing.T) {
	cfg := config.Defaults(t.TempDir())
	cfg.DayStartHour = 5
	cfg.DayBoundary = config.DayBoundaryStrict

	var buf bytes.Buffer
	if err := emitStatusJSON(&buf, cfg, platform.DaemonInfo{}, nil); err != nil {
		t.Fatalf("emitStatusJSON: %v", err)
	}
	var got statusJSON
	if err := json.Unmarshal(buf.Bytes(), &got); err != nil {
		t.Fatalf("unmarshal: %v\n%s", err, buf.String())
	}
	if got.DayStartHour != 5 || got.DayBoundary != "strict" {
		t.Errorf("status = %+v, want day_start_hour 5 and day_boundary strict", got)
	}
}

// "Could not ask launchd" must not read as "not loaded".
func TestEmitStatusJSON_SaysWhenTheDaemonStateIsUnknown(t *testing.T) {
	cfg := config.Defaults(t.TempDir())
	var buf bytes.Buffer
	if err := emitStatusJSON(&buf, cfg, platform.DaemonInfo{}, errors.New("launchctl: timed out")); err != nil {
		t.Fatalf("emitStatusJSON: %v", err)
	}
	var got statusJSON
	if err := json.Unmarshal(buf.Bytes(), &got); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if got.DaemonStatusError != "launchctl: timed out" {
		t.Errorf("daemon_status_error = %q", got.DaemonStatusError)
	}
	buf.Reset()
	_ = emitStatusJSON(&buf, cfg, platform.DaemonInfo{}, nil)
	if strings.Contains(buf.String(), "daemon_status_error") {
		t.Errorf("the field is published when there is no error:\n%s", buf.String())
	}
}

func TestResolveRange_UntilMustComeAfterSince(t *testing.T) {
	_, _, err := resolveRange("2026-07-10", "2026-07-09", time.UTC, 4)
	if err == nil {
		t.Fatal("--until the day before --since gave an empty window instead of an error")
	}
	// The message names the days that were asked for.
	if want := "--until (2026-07-09) is before --since (2026-07-10)"; err.Error() != want {
		t.Errorf("error = %q, want %q", err, want)
	}
	if _, _, err := resolveRange("2026-07-10", "2026-07-10", time.UTC, 4); err != nil {
		t.Errorf("a single day is a valid range: %v", err)
	}
}

func TestNoteIfCapped(t *testing.T) {
	var note, quiet bytes.Buffer
	noteIfCapped(&note, true)
	if got := note.String(); !strings.HasPrefix(got, "active-lens: this Mac has been awake without a break") || !strings.HasSuffix(got, "\n") {
		t.Errorf("the note does not say what happened: %q", got)
	}
	noteIfCapped(&quiet, false)
	if quiet.Len() != 0 {
		t.Errorf("a read that found its break must say nothing: %q", quiet.String())
	}
}

// A day of away without a sample in it was slept through; one without anything
// may mean the daemon is not running.
func TestNoSamplesHint(t *testing.T) {
	asleep := noSamplesHint(query.Report{Total: query.Totals{AwaySeconds: 86400}})
	nothing := noSamplesHint(query.Report{})
	if asleep == "" || nothing == "" || asleep == nothing {
		t.Errorf("asleep %q, nothing %q; want a hint of its own for each", asleep, nothing)
	}
	if got := noSamplesHint(query.Report{SampleCount: 1}); got != "" {
		t.Errorf("samples present: %q", got)
	}
}
