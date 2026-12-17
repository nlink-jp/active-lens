package mcpserver

import (
	"context"
	_ "embed"
	"encoding/json"
	"strings"
	"time"

	"github.com/nlink-jp/mcptool"

	"github.com/nlink-jp/active-lens/core/query"
	"github.com/nlink-jp/active-lens/core/store"
)

// usageMarkdown is the manual get_usage returns. usage_test.go holds it to the
// tools, the argument names and the error codes.
//
//go:embed usage.md
var usageMarkdown string

// instructions is what a client reads when it opens the server.
const instructions = "active-lens reports when this Mac was operated and for how long, from a local record of three states: operating (input), present (display on, no input) and away. " +
	"get_now gives the current state and session, get_report totals a period by day and hour, and get_timeline gives each day's start, end, sessions and breaks. " +
	"It does not know what was done or in which app. A day belongs to the date it began on and starts at 04:00 unless the user set another hour. " +
	"Read note when it is there: recording may have stopped. get_usage returns the manual, not the time spent."

const (
	maxReportDays   = 366
	maxTimelineDays = 31
)

// readOnly marks a tool that changes nothing and reaches nothing outside this
// machine.
var readOnly = json.RawMessage(`{"readOnlyHint":true,"openWorldHint":false}`)

type props map[string]any

// tool builds a definition. The schema is closed here, once for every tool.
func tool(name, description string, p props) mcptool.Tool {
	schema, err := json.Marshal(map[string]any{"type": "object", "properties": p, "additionalProperties": false})
	if err != nil {
		panic(err) // literals only
	}
	return mcptool.Tool{Name: name, Description: description, InputSchema: schema, Annotations: readOnly}
}

func str(description string) map[string]any {
	return map[string]any{"type": "string", "description": description}
}

func oneOf(values []string, description string) map[string]any {
	return map[string]any{"type": "string", "enum": values, "description": description}
}

// --- get_usage ---

func (s *service) addUsage(ms *mcptool.Server) error {
	return mcptool.AddNoArgs(ms, tool("get_usage",
		"Return this server's manual (markdown) — not the time spent at this Mac; the current state is get_now. "+
			"The manual covers every argument and answer, what the three states mean, how days are counted, and the error table.",
		props{}),
		func(context.Context) (any, error) { return mcptool.Text(usageMarkdown), nil })
}

// --- get_now ---

type nowAnswer struct {
	At           string      `json:"at"`
	State        string      `json:"state"`
	Recording    bool        `json:"recording"`
	LastSampleAt string      `json:"last_sample_at"`
	Session      *nowSession `json:"session"`
	Day          nowDay      `json:"day"`
	Note         string      `json:"note,omitempty"`
}

type nowSession struct {
	Open             bool    `json:"open"`
	Paused           bool    `json:"paused"`
	Start            string  `json:"start"`
	LastActiveAt     string  `json:"last_active_at"`
	ActiveSeconds    int64   `json:"active_seconds"`
	OperatingSeconds int64   `json:"operating_seconds"`
	PresentSeconds   int64   `json:"present_seconds"`
	CarriedIn        bool    `json:"carried_in"`
	Breaks           []pause `json:"breaks"`
}

type nowDay struct {
	Date          string `json:"date"`
	ActiveSeconds int64  `json:"active_seconds"`
}

// pause is a break: an absence inside a session.
type pause struct {
	Start   string `json:"start"`
	End     string `json:"end"`
	Seconds int64  `json:"seconds"`
}

func breaksOf(bs []query.Break, loc *time.Location) []pause {
	out := make([]pause, len(bs))
	for i, b := range bs {
		out[i] = pause{Start: stampUnix(b.StartUnix, loc), End: stampUnix(b.EndUnix, loc), Seconds: b.Seconds}
	}
	return out
}

func (s *service) addNow(ms *mcptool.Server) error {
	return mcptool.AddNoArgs(ms, tool("get_now",
		"Say whether this Mac is being operated right now: state (operating, present or away), whether recording is running, the latest work session with its breaks, and the active time of its day. "+
			"The session is the latest one even when it is over: when open is false it is not the current session. When recording is false, state is the last one recorded, not the current one.",
		props{}), s.nowTool)
}

func (s *service) nowTool(ctx context.Context) (any, error) {
	cfg, err := s.config()
	if err != nil {
		return nil, err
	}
	now := s.now()
	loc := now.Location()
	var n query.Now
	var e extent
	var capped bool
	err = view(ctx, cfg, func(r store.Reader) (err error) {
		if e, err = extentOf(r, cfg, now); err != nil {
			return err
		}
		samples, c, err := query.Samples(r, now, now, now, cfg, loc)
		if err != nil {
			return err
		}
		capped, n = c, query.BuildNow(samples, now, query.StaleAfter(cfg), query.Params(cfg), loc)
		return nil
	})
	if err != nil {
		return nil, err
	}
	// The state and its time are the last sample's, which may lie further back
	// than the read that settles the session.
	out := nowAnswer{
		At: stamp(now, loc), State: string(e.last.State), Recording: e.recording, LastSampleAt: stamp(e.last.TS, loc),
		Day: nowDay{Date: n.Day.Date, ActiveSeconds: n.Day.ActiveSeconds},
	}
	if c := n.Session; c != nil {
		out.Session = &nowSession{Open: c.Open, Paused: c.Paused, Start: stampUnix(c.StartUnix, loc), LastActiveAt: stampUnix(c.EndUnix, loc),
			ActiveSeconds: c.ActiveSeconds, OperatingSeconds: c.OperatingSeconds, PresentSeconds: c.PresentSeconds,
			CarriedIn: c.CarriedIn, Breaks: breaksOf(c.Breaks, loc)}
	}
	var notes []string
	if !e.recording {
		notes = append(notes, e.stopped(now), "state is the one of last_sample_at; session and day count nothing after it, and whether the session is still open or paused is not known.")
	}
	if capped {
		notes = append(notes, cappedNote())
	}
	out.Note = strings.Join(notes, " ")
	return out, nil
}

// --- get_report ---

type reportAnswer struct {
	span
	Total     query.Totals `json:"total"`
	Days      []reportDay  `json:"days"`
	HourOfDay []reportHour `json:"hour_of_day"`
	Record    record       `json:"record"`
	Note      string       `json:"note,omitempty"`
}

type reportDay struct {
	Date string `json:"date"`
	query.Totals
}

type reportHour struct {
	Hour int `json:"hour"`
	query.Totals
}

func (s *service) addReport(ms *mcptool.Server) error {
	return mcptool.Add(ms, tool("get_report",
		"Total the time this Mac was operated (operating), watched (present) and left (away) over a period of up to 366 days (default: the last 7): in all, per day, and per hour of the day. "+
			"Every second counts for the day it falls in. A day before the record begins or after its last sample has no entry; time inside it without samples counts as away. For when work began and ended, use get_timeline.",
		periodProps()), s.report)
}

func (s *service) report(ctx context.Context, a periodArgs) (any, error) {
	cfg, err := s.config()
	if err != nil {
		return nil, err
	}
	w, err := windowOf(a, cfg, s.now(), "get_report", maxReportDays)
	if err != nil {
		return nil, err
	}
	var rep query.Report
	var e extent
	var capped bool
	err = view(ctx, cfg, func(r store.Reader) error {
		samples, ex, c, err := w.samples(r, cfg)
		if err != nil {
			return err
		}
		e, capped, rep = ex, c, query.BuildReport(samples, w.since, w.until, query.Params(cfg), w.now.Location())
		return nil
	})
	if err != nil {
		return nil, err
	}
	out := reportAnswer{span: w.span(), Total: rep.Total, Days: make([]reportDay, len(rep.Days)), HourOfDay: make([]reportHour, len(rep.HourOfDay)),
		Record: w.record(e), Note: w.note(e, capped)}
	for i, d := range rep.Days {
		out.Days[i] = reportDay{Date: d.Date, Totals: d.Totals}
	}
	for i, h := range rep.HourOfDay {
		out.HourOfDay[i] = reportHour{Hour: i, Totals: h}
	}
	return out, nil
}

// --- get_timeline ---

type timelineAnswer struct {
	span
	Days   []timelineDay `json:"days"`
	Rules  rules         `json:"rules"`
	Record record        `json:"record"`
	Note   string        `json:"note,omitempty"`
}

type timelineDay struct {
	Date             string            `json:"date"`
	HasWork          bool              `json:"has_work"`
	WorkStart        *string           `json:"work_start"` // null when no work
	WorkEnd          *string           `json:"work_end"`
	CarriedIn        bool              `json:"carried_in"`
	CarriedOut       bool              `json:"carried_out"`
	ActiveSeconds    int64             `json:"active_seconds"`
	OperatingSeconds int64             `json:"operating_seconds"`
	PresentSeconds   int64             `json:"present_seconds"`
	Sessions         []timelineSession `json:"sessions"`
}

type timelineSession struct {
	Start            string  `json:"start"`
	End              string  `json:"end"`
	CarriedIn        bool    `json:"carried_in"`
	CarriedOut       bool    `json:"carried_out"`
	ActiveSeconds    int64   `json:"active_seconds"`
	OperatingSeconds int64   `json:"operating_seconds"`
	PresentSeconds   int64   `json:"present_seconds"`
	Breaks           []pause `json:"breaks"`
}

// rules are the settings the log was derived under.
type rules struct {
	BreakThresholdSeconds int64  `json:"break_threshold_seconds"`
	SessionGapSeconds     int64  `json:"session_gap_seconds"`
	IdleBeforeAwaySeconds int64  `json:"idle_before_away_seconds"`
	BriefVisitSeconds     int64  `json:"brief_visit_seconds"`
	DayStartHour          int    `json:"day_start_hour"`
	DayBoundary           string `json:"day_boundary"`
}

func (s *service) addTimeline(ms *mcptool.Server) error {
	return mcptool.Add(ms, tool("get_timeline",
		"Give the work log of this Mac, day by day, over a period of up to 31 days (default: the last 7): when activity began and ended, the sessions, and the breaks in them. "+
			"Every day of the period is there; has_work is false on one without activity. A session counts for the day it started on, so its end may lie on the next date. For totals over a longer period, use get_report.",
		periodProps()), s.timeline)
}

func (s *service) timeline(ctx context.Context, a periodArgs) (any, error) {
	cfg, err := s.config()
	if err != nil {
		return nil, err
	}
	w, err := windowOf(a, cfg, s.now(), "get_timeline", maxTimelineDays)
	if err != nil {
		return nil, err
	}
	loc := w.now.Location()
	var tl query.Timeline
	var e extent
	var capped bool
	err = view(ctx, cfg, func(r store.Reader) error {
		samples, ex, c, err := w.samples(r, cfg)
		if err != nil {
			return err
		}
		e, capped, tl = ex, c, query.BuildTimeline(samples, w.since, w.until, query.Params(cfg), loc)
		return nil
	})
	if err != nil {
		return nil, err
	}
	at := func(sec int64) string { return stampUnix(sec, loc) }
	out := timelineAnswer{span: w.span(), Days: make([]timelineDay, len(tl.Days)), Record: w.record(e), Note: w.note(e, capped),
		Rules: rules{BreakThresholdSeconds: tl.BreakThresholdSeconds, SessionGapSeconds: tl.SessionGapSeconds, IdleBeforeAwaySeconds: tl.IdleBeforeAwaySeconds,
			BriefVisitSeconds: tl.BriefVisitSeconds, DayStartHour: tl.DayStartHour, DayBoundary: tl.DayBoundary}}
	for i, d := range tl.Days {
		day := timelineDay{Date: d.Date, HasWork: d.HasWork, CarriedIn: d.CarriedIn, CarriedOut: d.CarriedOut,
			ActiveSeconds: d.ActiveSeconds, OperatingSeconds: d.OperatingSeconds, PresentSeconds: d.PresentSeconds,
			Sessions: make([]timelineSession, len(d.Sessions))}
		if d.HasWork {
			start, end := at(d.WorkStartUnix), at(d.WorkEndUnix)
			day.WorkStart, day.WorkEnd = &start, &end
		}
		for j, c := range d.Sessions {
			day.Sessions[j] = timelineSession{Start: at(c.StartUnix), End: at(c.EndUnix), CarriedIn: c.CarriedIn, CarriedOut: c.CarriedOut,
				ActiveSeconds: c.ActiveSeconds, OperatingSeconds: c.OperatingSeconds, PresentSeconds: c.PresentSeconds, Breaks: breaksOf(c.Breaks, loc)}
		}
		out.Days[i] = day
	}
	return out, nil
}
