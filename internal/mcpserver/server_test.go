package mcpserver

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/nlink-jp/mcp/client"
	"github.com/nlink-jp/mcptool"
	"github.com/nlink-jp/mcptool/tooltest"

	"github.com/nlink-jp/active-lens/core/activity"
	"github.com/nlink-jp/active-lens/core/query"
	"github.com/nlink-jp/active-lens/core/store"
)

const (
	op = activity.Operating
	pr = activity.Present
	aw = activity.Away
)

// tokyo is the zone the fixtures live in: nine hours off UTC, so an answer in
// the wrong zone shows.
var tokyo = time.FixedZone("JST", 9*3600)

// fixture is a record and a server reading it, with a clock the test sets.
type fixture struct {
	dir string
	now time.Time
}

func newFixture(t *testing.T) *fixture {
	return &fixture{dir: t.TempDir(), now: at(17, 15, 0)}
}

// at is a moment of December 2026, a Thursday the 17th.
func at(day, hour, minute int) time.Time {
	return time.Date(2026, 12, day, hour, minute, 0, 0, tokyo)
}

func (f *fixture) server(t testing.TB) *mcptool.Server {
	t.Helper()
	s, err := newServer(&service{configPath: filepath.Join(f.dir, "config.toml"), dataDir: f.dir, now: func() time.Time { return f.now }}, "test")
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func (f *fixture) config(t *testing.T, body string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(f.dir, "config.toml"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

type part struct {
	d  time.Duration
	st activity.State
}

// record lays the parts one after another from start, a sample every 15
// seconds and one at the very end.
func (f *fixture) record(t *testing.T, name string, start time.Time, parts ...part) {
	t.Helper()
	st, err := store.Open(filepath.Join(f.dir, name))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	put := func(ts time.Time, s activity.State) {
		if err := st.Append(activity.Sample{TS: ts, State: s}); err != nil {
			t.Fatal(err)
		}
	}
	for _, p := range parts {
		for ts := start; ts.Before(start.Add(p.d)); ts = ts.Add(15 * time.Second) {
			put(ts, p.st)
		}
		start = start.Add(p.d)
	}
	if n := len(parts); n > 0 {
		put(start, parts[n-1].st)
	}
}

const db = "activity.db"

func ask[T any](t *testing.T, c *client.Client, name, args string) T {
	t.Helper()
	var v T
	if err := json.Unmarshal([]byte(askRaw(t, c, name, args)), &v); err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	return v
}

func askRaw(t *testing.T, c *client.Client, name, args string) string {
	t.Helper()
	r := tooltest.Call(t, c, name, args)
	if r.IsError {
		e, _ := tooltest.ToolError(r)
		t.Fatalf("%s %s: %v", name, args, e)
	}
	var b struct{ Text string }
	if err := json.Unmarshal(r.Content[0], &b); err != nil {
		t.Fatal(err)
	}
	return b.Text
}

func wantError(t *testing.T, c *client.Client, name, args, code, argument string) *mcptool.Error {
	t.Helper()
	e, ok := tooltest.ToolError(tooltest.Call(t, c, name, args))
	if !ok {
		t.Errorf("%s %s: no tool error, want %s", name, args, code)
		return &mcptool.Error{}
	}
	if e.Code != code {
		t.Errorf("%s %s: %v, want %s", name, args, e, code)
	}
	if got, _ := e.Details["argument"].(string); got != argument {
		t.Errorf("%s %s: argument %q, want %q", name, args, got, argument)
	}
	return e
}

func TestProtocolAndSchemas(t *testing.T) {
	f := newFixture(t)
	tooltest.ProbeMatrix(t, f.server)
	s := f.server(t)
	tooltest.SchemaContract(t, s, tooltest.Contract{})
	for _, tl := range s.Tools() {
		if !strings.Contains(string(tl.Annotations), `"readOnlyHint":true`) {
			t.Errorf("%s is not marked read-only", tl.Name)
		}
	}
}

var dataTools = []string{"get_now", "get_report", "get_timeline"}

// Reading before anything was recorded is an answer about that, and creates
// nothing. The server goes on and sees the record once it is there.
func TestRecordComesAndGoes(t *testing.T) {
	f := newFixture(t)
	c := tooltest.Open(t, f.server)
	none := func(when string) {
		t.Helper()
		for _, name := range dataTools {
			if e := wantError(t, c, name, `{}`, CodeNoData, ""); !strings.Contains(e.Message, "active-lens install") {
				t.Errorf("%s: no way out in %q", when, e.Message)
			}
		}
	}
	none("no file")
	if es, _ := os.ReadDir(f.dir); len(es) != 0 {
		t.Errorf("reading created %v", es)
	}
	if r := tooltest.Call(t, c, "get_usage", `{}`); r.IsError {
		t.Error("the manual needs no record")
	}
	f.record(t, db, f.now) // the daemon made the file and took no sample yet
	none("no sample")

	f.record(t, db, at(17, 14, 0), part{time.Hour, op})
	if got := ask[nowAnswer](t, c, "get_now", `{}`); got.State != "operating" || !got.Recording {
		t.Errorf("after the first samples: %+v", got)
	}

	if err := os.WriteFile(filepath.Join(f.dir, db), []byte("not a database at all, only some text here\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, name := range dataTools {
		if e := wantError(t, c, name, `{}`, CodeStoreUnreadable, ""); !e.Retryable {
			t.Errorf("%s: an unreadable record should be worth another call", name)
		}
	}
}

func TestNow(t *testing.T) {
	f := newFixture(t)
	// 09:00–12:00 work, 12:00–13:00 lunch, 13:00–15:00 work of which the last
	// half hour without input.
	f.record(t, db, at(17, 4, 0), part{5 * time.Hour, aw}, part{3 * time.Hour, op}, part{time.Hour, aw}, part{90 * time.Minute, op}, part{30 * time.Minute, pr})
	c := tooltest.Open(t, f.server)
	now := func() nowAnswer { t.Helper(); return ask[nowAnswer](t, c, "get_now", `{}`) }

	got := now()
	want := nowAnswer{At: "2026-12-17T15:00:00+09:00", State: "present", Recording: true, LastSampleAt: "2026-12-17T15:00:00+09:00",
		Session: &nowSession{Open: true, Start: "2026-12-17T09:00:00+09:00", LastActiveAt: "2026-12-17T15:00:00+09:00",
			ActiveSeconds: 5 * 3600, OperatingSeconds: 4*3600 + 1800, PresentSeconds: 1800,
			Breaks: []pause{{"2026-12-17T12:00:00+09:00", "2026-12-17T13:00:00+09:00", 3600}}},
		Day: nowDay{"2026-12-17", 5 * 3600}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("working:\n got  %+v %+v\n want %+v %+v", got, got.Session, want, want.Session)
	}

	// Recording stops. The state is the last one, and the answer says so.
	f.now = at(17, 16, 30)
	if got = now(); got.Recording || got.State != "present" || !got.Session.Open || !got.Session.Paused ||
		got.LastSampleAt != "2026-12-17T15:00:00+09:00" || !strings.Contains(got.Note, "recorded for 90 minutes") || !strings.Contains(got.Note, "still open or paused is not known") {
		t.Errorf("stopped: %+v %+v", got, got.Session)
	}
	// Long enough, and nothing is left in the read that settles the session.
	f.now = at(27, 12, 0)
	if got = now(); got.Recording || got.State != "present" || got.Session != nil || got.Day.ActiveSeconds != 0 || !strings.Contains(got.Note, "recorded for 9 days") {
		t.Errorf("long stopped: %+v", got)
	}
	// The clock was set back: what lies ahead of it is not the present.
	f.now = at(17, 10, 0)
	if got = now(); got.State != "operating" || !got.Recording || got.LastSampleAt != "2026-12-17T10:00:00+09:00" || got.Session.LastActiveAt != "2026-12-17T10:00:00+09:00" {
		t.Errorf("clock set back: %+v %+v", got, got.Session)
	}
}

func TestNow_AFinishedSessionIsNotOpen(t *testing.T) {
	f := newFixture(t)
	f.record(t, db, at(17, 4, 0), part{time.Hour, op}, part{10 * time.Hour, aw})
	c := tooltest.Open(t, f.server)
	got := ask[nowAnswer](t, c, "get_now", `{}`)
	if got.State != "away" || !got.Recording || got.Session == nil || got.Session.Open || got.Session.Paused || got.Note != "" || got.Session.Breaks == nil {
		t.Errorf("got %+v %+v", got, got.Session)
	}
}

func TestReport(t *testing.T) {
	f := newFixture(t)
	// Every day 10:00–12:00 operating and 12:00–12:30 present, from the 1st.
	for d := 1; d <= 17; d++ {
		if d == 14 {
			continue // the Mac was off
		}
		f.record(t, db, at(d, 10, 0), part{2 * time.Hour, op}, part{30 * time.Minute, pr}, part{30 * time.Minute, op}, part{2 * time.Hour, aw})
	}
	c := tooltest.Open(t, f.server)
	got := ask[reportAnswer](t, c, "get_report", `{}`)
	if got.Since != "2026-12-11" || got.Until != "2026-12-17" || got.From != "2026-12-11T04:00:00+09:00" || got.To != "2026-12-17T15:00:00+09:00" {
		t.Errorf("default period = %+v", got.span)
	}
	// Six days with samples; the 14th lies between two of them, so it is away.
	if got.Total.OperatingSeconds != 6*9000 || got.Total.PresentSeconds != 6*1800 || len(got.Days) != 7 || got.Days[3].Date != "2026-12-14" || got.Days[3].AwaySeconds != 86400 {
		t.Errorf("total %+v days %+v", got.Total, got.Days)
	}
	if len(got.HourOfDay) != 24 || got.HourOfDay[10].Hour != 10 || got.HourOfDay[10].OperatingSeconds != 6*3600 || got.HourOfDay[12].PresentSeconds != 6*1800 {
		t.Errorf("hours = %+v", got.HourOfDay)
	}
	if want := (record{"2026-12-01T10:00:00+09:00", "2026-12-17T15:00:00+09:00", true}); got.Record != want || got.Note != "" {
		t.Errorf("record %+v note %q", got.Record, got.Note)
	}

	for args, want := range map[string][3]string{
		`{"until":"2026-12-10"}`:                      {"2026-12-04", "2026-12-10", "2026-12-11T04:00:00+09:00"},
		`{"since":"2026-12-03"}`:                      {"2026-12-03", "2026-12-17", "2026-12-17T15:00:00+09:00"},
		`{"since":"2026-12-03","until":"2026-12-03"}`: {"2026-12-03", "2026-12-03", "2026-12-04T04:00:00+09:00"},
		`{"since":"2026-12-16","until":"2027-01-31"}`: {"2026-12-16", "2026-12-17", "2026-12-17T15:00:00+09:00"},
		`{"period":"today"}`:                          {"2026-12-17", "2026-12-17", "2026-12-17T15:00:00+09:00"},
		`{"period":"this_month"}`:                     {"2026-12-01", "2026-12-17", "2026-12-17T15:00:00+09:00"},
		`{"period":"last_month"}`:                     {"2026-11-01", "2026-11-30", "2026-12-01T04:00:00+09:00"},
	} {
		if got := ask[reportAnswer](t, c, "get_report", args); got.Since != want[0] || got.Until != want[1] || got.To != want[2] {
			t.Errorf("%s = %+v, want %v", args, got.span, want)
		}
		if got := ask[timelineAnswer](t, c, "get_timeline", args); got.Since != want[0] || got.Until != want[1] || got.To != want[2] {
			t.Errorf("timeline %s = %+v, want %v", args, got.span, want)
		}
	}

	// Nothing was recorded then, and that is not "no activity".
	nov := ask[reportAnswer](t, c, "get_report", `{"period":"last_month"}`)
	if nov.Total != (query.Totals{}) || nov.Days == nil || len(nov.Days) != 0 || !strings.Contains(nov.Note, "The record begins at 2026-12-01T10:00:00+09:00") {
		t.Errorf("before the record: %+v, note %q", nov.Total, nov.Note)
	}
	// Before the day turns over it is still the day before.
	f.now = at(18, 3, 59)
	if got := ask[reportAnswer](t, c, "get_report", `{"period":"today"}`); got.Since != "2026-12-17" || !strings.Contains(got.Note, "No sample has been recorded for 12 hours") {
		t.Errorf("at 03:59: %+v, note %q", got.span, got.Note)
	}
	// A stop now takes nothing away from a period that was over before it.
	if got := ask[reportAnswer](t, c, "get_report", `{"since":"2026-12-10","until":"2026-12-12"}`); got.Note != "" || got.Record.Recording {
		t.Errorf("a past period: note %q, record %+v", got.Note, got.Record)
	}
}

func TestTimeline(t *testing.T) {
	f := newFixture(t)
	// An evening from 22:00 past midnight to 01:00 with a break, and nothing on
	// the day after.
	f.record(t, db, at(14, 12, 0), part{10 * time.Hour, aw}, part{time.Hour, op}, part{20 * time.Minute, aw}, part{100 * time.Minute, pr}, part{time.Second, op}, part{62*time.Hour - time.Second, aw})
	c := tooltest.Open(t, f.server)
	raw := askRaw(t, c, "get_timeline", `{"since":"2026-12-14"}`)
	for _, no := range []string{"segments", "blocks", "_unix"} {
		if strings.Contains(raw, no) {
			t.Errorf("the answer holds %q", no)
		}
	}
	got := ask[timelineAnswer](t, c, "get_timeline", `{"since":"2026-12-14"}`)
	if len(got.Days) != 4 {
		t.Fatalf("%d days, want every one of the period", len(got.Days))
	}
	d := got.Days[0]
	if !d.HasWork || *d.WorkStart != "2026-12-14T22:00:00+09:00" || !strings.HasPrefix(*d.WorkEnd, "2026-12-15T01:00:") || len(d.Sessions) != 1 ||
		!reflect.DeepEqual(d.Sessions[0].Breaks, []pause{{"2026-12-14T23:00:00+09:00", "2026-12-14T23:20:00+09:00", 1200}}) {
		t.Errorf("the evening = %+v", d)
	}
	if d.ActiveSeconds != d.OperatingSeconds+d.PresentSeconds || d.PresentSeconds != 6000 {
		t.Errorf("seconds = %+v", d)
	}
	if d = got.Days[1]; d.Date != "2026-12-15" || d.HasWork || d.WorkStart != nil || d.WorkEnd != nil || d.Sessions == nil {
		t.Errorf("the empty day = %+v", d)
	}
	if want := (rules{600, 4 * 3600, 600, 120, 4, "session"}); got.Rules != want {
		t.Errorf("rules = %+v, want %+v", got.Rules, want)
	}

	// Settings changed while the server runs count on the next call: the day now
	// begins at midnight and cuts the evening.
	f.config(t, "[work]\nday_start_hour = 0\nday_boundary = \"strict\"\n")
	got = ask[timelineAnswer](t, c, "get_timeline", `{"since":"2026-12-14"}`)
	first, second := got.Days[0], got.Days[1]
	if !first.CarriedOut || !first.Sessions[0].CarriedOut || *first.WorkEnd != "2026-12-15T00:00:00+09:00" ||
		!second.CarriedIn || !second.Sessions[0].CarriedIn || *second.WorkStart != "2026-12-15T00:00:00+09:00" || got.Rules.DayBoundary != "strict" || got.Rules.DayStartHour != 0 {
		t.Errorf("strict: %+v / %+v / %+v", first, second, got.Rules)
	}
}

// The limits are days of the calendar, whatever the clocks do inside them.
func TestRangeLimits(t *testing.T) {
	ny, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Skip("no tzdata")
	}
	f := newFixture(t)
	f.record(t, db, at(17, 14, 0), part{time.Hour, op})
	c := tooltest.Open(t, f.server)
	for _, now := range []time.Time{f.now, time.Date(2026, 11, 20, 12, 0, 0, 0, ny), time.Date(2026, 3, 25, 4, 0, 0, 0, ny), time.Date(2026, 3, 8, 12, 0, 0, 0, ny)} {
		f.now = now.AddDate(1, 0, 0) // after the only samples
		for tool, limit := range map[string]int{"get_report": 366, "get_timeline": 31} {
			since := func(n int) string {
				return fmt.Sprintf(`{"since":%q}`, f.now.AddDate(0, 0, 1-n).Format("2006-01-02"))
			}
			if r := tooltest.Call(t, c, tool, since(limit)); r.IsError {
				e, _ := tooltest.ToolError(r)
				t.Errorf("%s at %s: %d days refused: %v", tool, f.now, limit, e)
			}
			if e := wantError(t, c, tool, since(limit+1), CodeRangeTooLarge, ""); e.Details["days"] != float64(limit+1) || e.Details["max_days"] != float64(limit) {
				t.Errorf("%s at %s: details %v", tool, f.now, e.Details)
			}
		}
	}
	wantError(t, c, "get_report", `{"since":"0001-01-01"}`, CodeRangeTooLarge, "")
}

func TestRefusedArguments(t *testing.T) {
	f := newFixture(t)
	c := tooltest.Open(t, f.server) // refused before the record is looked for
	for _, tc := range []struct{ args, argument string }{
		{`{"since":"2026-12-18"}`, "since"},
		{`{"since":"yesterday"}`, "since"},
		{`{"since":"2026-02-30"}`, "since"},
		{`{"since":"2026-12-10T09:00"}`, "since"},
		{`{"until":"12/10"}`, "until"},
		{`{"since":"2026-12-10","until":"2026-12-09"}`, "until"},
		{`{"period":"this_week"}`, "period"},
		{`{"period":"today","since":"2026-12-10"}`, "period"},
		{`{"period":"last_month","until":"2026-12-10"}`, "period"},
		{`{"days":7}`, "days"},
		{`{"since":20261210}`, "since"},
	} {
		for _, name := range []string{"get_report", "get_timeline"} {
			wantError(t, c, name, tc.args, mcptool.CodeInvalidArguments, tc.argument)
		}
	}
	wantError(t, c, "get_now", `{"since":"2026-12-10"}`, mcptool.CodeInvalidArguments, "since")
}

func TestConfig(t *testing.T) {
	f := newFixture(t)
	f.record(t, db, at(17, 14, 0), part{time.Hour, op})
	f.record(t, "else?where.db", at(17, 14, 0), part{time.Hour, pr})
	c := tooltest.Open(t, f.server)
	if got := ask[nowAnswer](t, c, "get_now", `{}`); got.State != "operating" {
		t.Errorf("default record: %+v", got)
	}
	f.config(t, fmt.Sprintf("[storage]\ndb_path = %q\n", filepath.Join(f.dir, "else?where.db")))
	if got := ask[nowAnswer](t, c, "get_now", `{}`); got.State != "present" {
		t.Errorf("after db_path changed: %+v", got)
	}
	for _, body := range []string{"[work]\nbreak_minute = 5\n", "[work]\nday_start_hour = 24\n", "not toml"} {
		f.config(t, body)
		for _, name := range dataTools {
			if e := wantError(t, c, name, `{}`, CodeConfigInvalid, ""); !strings.Contains(e.Message, "config.toml") {
				t.Errorf("%q: the message does not name the file: %s", body, e.Message)
			}
		}
	}
	if r := tooltest.Call(t, c, "get_usage", `{}`); r.IsError {
		t.Error("the manual needs no config")
	}
}

// A Mac awake without a break for longer than the read goes back.
func TestCappedReadIsNoted(t *testing.T) {
	f := newFixture(t)
	f.record(t, db, f.now.Add(-query.MaxLookback-7*24*time.Hour), part{query.MaxLookback + 7*24*time.Hour, op})
	c := tooltest.Open(t, f.server)
	if got := ask[nowAnswer](t, c, "get_now", `{}`); !strings.HasPrefix(got.Note, "This Mac has been awake without a break") {
		t.Errorf("get_now: note %q", got.Note)
	}
	for _, name := range []string{"get_report", "get_timeline"} {
		if got := ask[struct{ Note string }](t, c, name, `{"period":"today"}`); !strings.HasPrefix(got.Note, "This Mac has been awake without a break") {
			t.Errorf("%s: note %q", name, got.Note)
		}
	}
}
