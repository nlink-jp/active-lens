package cmd

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	ossignal "os/signal"
	"path/filepath"
	"strconv"
	"syscall"
	"time"

	"github.com/nlink-jp/active-lens/core/activity"
	"github.com/nlink-jp/active-lens/core/aggregate"
	"github.com/nlink-jp/active-lens/core/config"
	"github.com/nlink-jp/active-lens/core/platform"
	"github.com/nlink-jp/active-lens/core/query"
	"github.com/nlink-jp/active-lens/core/sampler"
	"github.com/nlink-jp/active-lens/core/signal"
	"github.com/nlink-jp/active-lens/core/store"
)

// loadConfig resolves the config file and data dir, then loads config.
func loadConfig() (config.Config, error) {
	dataDir, err := platform.DataDir()
	if err != nil {
		return config.Config{}, err
	}
	cfgPath, err := platform.ConfigFilePath()
	if err != nil {
		return config.Config{}, err
	}
	return config.Load(cfgPath, dataDir)
}

// idleBeforeAwayGloss says what the idle_before_away setting does to the
// numbers, since "10m" alone does not tell a reader that active time moved.
func idleBeforeAwayGloss(minutes int) string {
	if minutes <= 0 {
		return "off (no input before the display goes off stays present)"
	}
	return fmt.Sprintf("%dm (no input up to this long before the display goes off counts as away)", minutes)
}

// briefVisitGloss says what the brief_visit setting does to the work log.
func briefVisitGloss(minutes, breakMinutes int) string {
	if minutes <= 0 {
		return "off (any activity between two breaks is work)"
	}
	return fmt.Sprintf("%dm (activity up to this long between two away spans of %dm or more is not work)",
		minutes, breakMinutes)
}

// dayBoundaryGloss explains a day_boundary value in one clause, so `doctor`
// answers "which day does work past the boundary count against" without the
// reader going to the config docs.
func dayBoundaryGloss(mode string) string {
	if mode == config.DayBoundaryStrict {
		return "work past the boundary counts against the new day"
	}
	return "a session stays on the day it started"
}

// --- daemon ---------------------------------------------------------------

func runDaemon(args []string) error {
	fs := flag.NewFlagSet("daemon", flag.ContinueOnError)
	if err := fs.Parse(args); err != nil {
		return err
	}
	cfg, err := loadConfig()
	if err != nil {
		return err
	}
	st, err := store.Open(cfg.DBPath)
	if err != nil {
		return err
	}
	defer st.Close()

	ctx, stop := ossignal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	interval := time.Duration(cfg.IntervalSeconds) * time.Second
	fmt.Fprintf(os.Stderr, "active-lens daemon: sampling every %s, threshold %.0fs, db %s\n",
		interval, cfg.ActiveThresholdSeconds, cfg.DBPath)

	sampler.Run(ctx, signal.NewSampler(), st, interval, cfg.ActiveThresholdSeconds,
		time.Now, func(e error) {
			fmt.Fprintf(os.Stderr, "active-lens daemon: sample error: %v\n", e)
		})
	fmt.Fprintln(os.Stderr, "active-lens daemon: stopped")
	return nil
}

// --- now ------------------------------------------------------------------

// noteIfCapped says so when the read stopped short of a break. On stderr:
// stdout may be a JSON document.
func noteIfCapped(w io.Writer, capped bool) {
	if !capped {
		return
	}
	fmt.Fprintf(w, "active-lens: %s\n", query.CappedNote)
}

func runNow(args []string) error {
	fs := flag.NewFlagSet("now", flag.ContinueOnError)
	asJSON := fs.Bool("json", false, "emit JSON")
	if err := fs.Parse(args); err != nil {
		return err
	}
	cfg, err := loadConfig()
	if err != nil {
		return err
	}
	st, err := store.Open(cfg.DBPath)
	if err != nil {
		return err
	}
	defer st.Close()

	loc := time.Local
	now := time.Now().In(loc)
	samples, capped, err := query.Samples(st, now, now, now, cfg, loc)
	if err != nil {
		return err
	}
	noteIfCapped(os.Stderr, capped)
	n := query.BuildNow(samples, now, query.StaleAfter(cfg), query.Params(cfg), loc)

	if *asJSON {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(n)
	}
	printNowHuman(os.Stdout, n, query.Lookback(cfg))
	return nil
}

// --- today / report -------------------------------------------------------

func runToday(args []string) error {
	fs := flag.NewFlagSet("today", flag.ContinueOnError)
	asJSON := fs.Bool("json", false, "emit JSON")
	if err := fs.Parse(args); err != nil {
		return err
	}
	cfg, err := loadConfig()
	if err != nil {
		return err
	}
	loc := time.Local
	now := time.Now().In(loc)
	since := aggregate.LogicalDayStart(now, cfg.DayStartHour)
	return emitReport(os.Stdout, cfg, since, now, loc, *asJSON)
}

func runReport(args []string) error {
	fs := flag.NewFlagSet("report", flag.ContinueOnError)
	sinceStr := fs.String("since", "", "start date YYYY-MM-DD (default: 7 days ago)")
	untilStr := fs.String("until", "", "end date YYYY-MM-DD, inclusive (default: today)")
	fs.Bool("month", false, "this month: its first logical day through now (not with --since/--until)")
	fs.Bool("last-month", false, "the whole of the previous month (not with --since/--until)")
	asJSON := fs.Bool("json", false, "emit JSON")
	if err := fs.Parse(args); err != nil {
		return err
	}
	cfg, err := loadConfig()
	if err != nil {
		return err
	}
	loc := time.Local
	since, until, ok, err := monthWindow(fs, time.Now().In(loc), cfg.DayStartHour)
	if err != nil {
		return err
	}
	if !ok {
		since, until, err = resolveRange(*sinceStr, *untilStr, loc, cfg.DayStartHour)
		if err != nil {
			return err
		}
	}
	return emitReport(os.Stdout, cfg, since, until, loc, *asJSON)
}

func runTimeline(args []string) error {
	fs := flag.NewFlagSet("timeline", flag.ContinueOnError)
	sinceStr := fs.String("since", "", "start date YYYY-MM-DD (default: 7 days ago)")
	untilStr := fs.String("until", "", "end date YYYY-MM-DD, inclusive (default: today)")
	days := fs.Int("days", 0, "the last N logical days, ending now (overrides --since/--until)")
	fs.Bool("month", false, "this month: its first logical day through now (not with --since/--until/--days)")
	fs.Bool("last-month", false, "the whole of the previous month (not with --since/--until/--days)")
	asJSON := fs.Bool("json", false, "emit JSON")
	if err := fs.Parse(args); err != nil {
		return err
	}
	cfg, err := loadConfig()
	if err != nil {
		return err
	}
	loc := time.Local

	since, until, ok, err := monthWindow(fs, time.Now().In(loc), cfg.DayStartHour)
	if err != nil {
		return err
	}
	if !ok {
		if *days > 0 {
			since, until, err = resolveLastDays(*days, loc, cfg.DayStartHour)
		} else {
			since, until, err = resolveRange(*sinceStr, *untilStr, loc, cfg.DayStartHour)
		}
		if err != nil {
			return err
		}
	}

	st, err := store.Open(cfg.DBPath)
	if err != nil {
		return err
	}
	defer st.Close()
	// Read before the window so a session that began earlier is derived whole;
	// BuildTimeline emits only the days inside [since, until].
	samples, capped, err := query.Samples(st, since, until, time.Now(), cfg, loc)
	if err != nil {
		return err
	}
	noteIfCapped(os.Stderr, capped)
	tl := query.BuildTimeline(samples, since, until, query.Params(cfg), loc)

	if *asJSON {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(tl)
	}
	printTimelineHuman(os.Stdout, tl, loc)
	if tl.SampleCount == 0 {
		// Not "is the daemon running?": a range the record brackets has no
		// samples because the machine was asleep through it.
		fmt.Println("\nNo samples in this range: nothing was recorded during it (the machine was asleep, or the daemon was not running). Check: active-lens status")
	}
	return nil
}

// emitReport queries the window, aggregates, and writes human or JSON output.
func emitReport(w io.Writer, cfg config.Config, since, until time.Time, loc *time.Location, asJSON bool) error {
	st, err := store.Open(cfg.DBPath)
	if err != nil {
		return err
	}
	defer st.Close()

	// The read `timeline` uses, so the two agree about every instant (ADR 0005).
	samples, capped, err := query.Samples(st, since, until, time.Now(), cfg, loc)
	if err != nil {
		return err
	}
	noteIfCapped(os.Stderr, capped)
	rep := query.BuildReport(samples, since, until, query.Params(cfg), loc)

	if asJSON {
		enc := json.NewEncoder(w)
		enc.SetIndent("", "  ")
		return enc.Encode(rep)
	}
	printReportHuman(w, rep)
	if hint := noSamplesHint(rep); hint != "" {
		fmt.Fprintln(w, "\n"+hint)
	}
	return nil
}

// noSamplesHint is the line under a report with no samples in its range. A
// range the record brackets is counted as away without a sample in it — the
// machine was asleep, or the daemon stopped — and "is the daemon running?"
// under a table of away time would be the wrong question.
func noSamplesHint(rep query.Report) string {
	if rep.SampleCount > 0 {
		return ""
	}
	if rep.Total.OperatingSeconds+rep.Total.PresentSeconds+rep.Total.AwaySeconds == 0 {
		return "No samples in this range. Is the daemon running? Try: active-lens status"
	}
	return "No samples in this range: nothing was recorded during it (the machine was asleep, or the daemon was not running)."
}

// --- export ---------------------------------------------------------------

func runExport(args []string) error {
	fs := flag.NewFlagSet("export", flag.ContinueOnError)
	format := fs.String("format", "csv", "output format: csv|json")
	sinceStr := fs.String("since", "", "start date YYYY-MM-DD (default: 7 days ago)")
	untilStr := fs.String("until", "", "end date YYYY-MM-DD, inclusive (default: today)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *format != "csv" && *format != "json" {
		return fmt.Errorf("--format must be csv or json, got %q", *format)
	}
	cfg, err := loadConfig()
	if err != nil {
		return err
	}
	loc := time.Local
	since, until, err := resolveRange(*sinceStr, *untilStr, loc, cfg.DayStartHour)
	if err != nil {
		return err
	}
	st, err := store.Open(cfg.DBPath)
	if err != nil {
		return err
	}
	defer st.Close()
	samples, err := st.Query(since, until)
	if err != nil {
		return err
	}
	if *format == "json" {
		return exportJSON(os.Stdout, samples)
	}
	return exportCSV(os.Stdout, samples)
}

func exportCSV(w io.Writer, samples []activity.Sample) error {
	cw := csv.NewWriter(w)
	defer cw.Flush()
	if err := cw.Write([]string{"unix", "iso8601", "state"}); err != nil {
		return err
	}
	for _, s := range samples {
		rec := []string{
			strconv.FormatInt(s.TS.Unix(), 10),
			s.TS.Format(time.RFC3339),
			string(s.State),
		}
		if err := cw.Write(rec); err != nil {
			return err
		}
	}
	return cw.Error()
}

func exportJSON(w io.Writer, samples []activity.Sample) error {
	type row struct {
		Unix  int64  `json:"unix"`
		ISO   string `json:"iso8601"`
		State string `json:"state"`
	}
	out := make([]row, 0, len(samples))
	for _, s := range samples {
		out = append(out, row{s.TS.Unix(), s.TS.Format(time.RFC3339), string(s.State)})
	}
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(out)
}

// --- status / doctor ------------------------------------------------------

func runStatus(args []string) error {
	fs := flag.NewFlagSet("status", flag.ContinueOnError)
	asJSON := fs.Bool("json", false, "emit JSON")
	if err := fs.Parse(args); err != nil {
		return err
	}
	cfg, err := loadConfig()
	if err != nil {
		return err
	}
	info, derr := platform.DaemonStatus()

	if *asJSON {
		return emitStatusJSON(os.Stdout, cfg, info, derr)
	}

	fmt.Printf("Daemon:   ")
	if derr != nil {
		fmt.Printf("unknown (%v)\n", derr)
	} else {
		state := "not installed"
		if info.Loaded {
			state = "loaded (running)"
		} else if info.ConfigPath != "" {
			if _, e := os.Stat(info.ConfigPath); e == nil {
				state = "installed, not loaded"
			}
		}
		fmt.Printf("%s [%s]\n", state, info.Label)
	}
	fmt.Printf("DB path:  %s\n", cfg.DBPath)
	fmt.Printf("Interval: %ds   Threshold: %.0fs   MaxGap: %ds\n",
		cfg.IntervalSeconds, cfg.ActiveThresholdSeconds, cfg.MaxGapSeconds)

	st, err := store.Open(cfg.DBPath)
	if err != nil {
		return err
	}
	defer st.Close()
	last, ok, err := st.Last()
	if err != nil {
		return err
	}
	if !ok {
		fmt.Println("Last:     (no samples yet)")
	} else {
		fmt.Printf("Last:     %s  %s (%s ago)\n",
			last.TS.In(time.Local).Format("2006-01-02 15:04:05"),
			last.State, time.Since(last.TS).Round(time.Second))
	}
	return nil
}

// emitStatusJSON writes the machine-readable status the GUI consumes.
func emitStatusJSON(w io.Writer, cfg config.Config, info platform.DaemonInfo, daemonErr error) error {
	cfgPath, _ := platform.ConfigFilePath()
	s := statusJSON{
		DaemonLoaded:     info.Loaded,
		DaemonLabel:      info.Label,
		ConfigPath:       cfgPath,
		DBPath:           cfg.DBPath,
		IntervalSeconds:  cfg.IntervalSeconds,
		ThresholdSeconds: cfg.ActiveThresholdSeconds,
		MaxGapSeconds:    cfg.MaxGapSeconds,
		DayStartHour:     cfg.DayStartHour,
		DayBoundary:      cfg.DayBoundary,
	}
	// "Could not ask launchd" is not "not loaded": say which, so a consumer does
	// not offer to enable recording that is already running.
	if daemonErr != nil {
		s.DaemonStatusError = daemonErr.Error()
	}
	if info.ConfigPath != "" {
		if _, e := os.Stat(info.ConfigPath); e == nil {
			s.DaemonInstalled = true
		}
	}
	if st, err := store.Open(cfg.DBPath); err == nil {
		defer st.Close()
		if last, ok, err := st.Last(); err == nil && ok {
			s.LastSampleUnix = last.TS.Unix()
			s.LastSampleState = string(last.State)
		}
	}
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(s)
}

func runDoctor(args []string) error {
	fs := flag.NewFlagSet("doctor", flag.ContinueOnError)
	if err := fs.Parse(args); err != nil {
		return err
	}
	cfgPath, _ := platform.ConfigFilePath()
	dataDir, _ := platform.DataDir()
	cfg, err := loadConfig()
	if err != nil {
		return err
	}
	fmt.Printf("Config file: %s\n", cfgPath)
	if _, e := os.Stat(cfgPath); e == nil {
		fmt.Println("             (present)")
	} else {
		fmt.Println("             (absent — using defaults)")
	}
	fmt.Printf("Data dir:    %s\n", dataDir)
	fmt.Printf("DB path:     %s\n", cfg.DBPath)
	fmt.Printf("Interval:    %ds\nThreshold:   %.0fs\nMaxGap:      %ds\n",
		cfg.IntervalSeconds, cfg.ActiveThresholdSeconds, cfg.MaxGapSeconds)
	// These four decide how the work log reads, so surface what resolved.
	fmt.Printf("Break:       %dm\nSessionGap:  %dm\nDayStart:    %02d:00\n",
		cfg.BreakMinutes, cfg.SessionGapMinutes, cfg.DayStartHour)
	fmt.Printf("DayBoundary: %s (%s)\n", cfg.DayBoundary, dayBoundaryGloss(cfg.DayBoundary))
	fmt.Printf("IdleBeforeAway: %s\n", idleBeforeAwayGloss(cfg.IdleBeforeAwayMinutes))
	fmt.Printf("BriefVisit:  %s\n", briefVisitGloss(cfg.BriefVisitMinutes, cfg.BreakMinutes))

	fmt.Print("Signals:     ")
	snap, serr := signal.NewSampler().Snapshot()
	if serr != nil {
		fmt.Printf("FAILED (%v)\n", serr)
	} else {
		fmt.Printf("ok (idle=%.0fs displayAsleep=%v locked=%v)\n",
			snap.IdleSeconds, snap.DisplayAsleep, snap.Locked)
	}
	return nil
}

// --- install / uninstall --------------------------------------------------

func runInstall(args []string) error {
	fs := flag.NewFlagSet("install", flag.ContinueOnError)
	if err := fs.Parse(args); err != nil {
		return err
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	exe, err = filepath.Abs(exe)
	if err != nil {
		return err
	}
	info, err := platform.InstallDaemon(exe)
	if err != nil {
		return err
	}
	fmt.Printf("Installed LaunchAgent %s\n  config: %s\n  loaded: %v\n",
		info.Label, info.ConfigPath, info.Loaded)
	fmt.Println("The daemon now starts at login and samples in the background.")
	return nil
}

func runUninstall(args []string) error {
	fs := flag.NewFlagSet("uninstall", flag.ContinueOnError)
	if err := fs.Parse(args); err != nil {
		return err
	}
	info, err := platform.UninstallDaemon()
	if err != nil {
		return err
	}
	fmt.Printf("Removed LaunchAgent %s (%s)\n", info.Label, info.ConfigPath)
	return nil
}
