# Changelog

All notable changes to active-lens are documented here. The format follows
[Keep a Changelog](https://keepachangelog.com/), and the project adheres to
[Semantic Versioning](https://semver.org/).

## [Unreleased]

### Fixed

- Release archives no longer contain the absolute paths of the machine that built
  them (`go build -trimpath`), and `make verify-release` refuses an
  archive that does.

## [0.9.0] - 2026-12-17

### Added

- **`active-lens mcp`: an MCP server that lets an agent read the record** over
  stdio (ADR 0006). `get_now` gives the current state and session, `get_report`
  totals a period of up to 366 days by day and hour, `get_timeline` gives the
  work log of up to 31 days, and `get_usage` is the manual. It only reads: it
  takes no sample, creates and changes no file, and makes no connection. What
  an agent reads goes to its model's provider — see "Privacy" in the README.

### Fixed

- **A `storage.db_path` holding a `?` is now used as written.** The path went
  into the SQLite connection string unescaped, so the `?` ended it there: the
  samples were recorded in another file, without an error. If your path has
  one, the old record is in the file named by the part before it.
- **A day whose `day_start_hour` the clocks skip now begins at the change.**
  Where daylight saving starts at that hour (with `day_start_hour = 2`, most of
  the US and the EU; with `0`, Chile) the boundary landed an hour off and the
  days after it followed. In zones that skip midnight, `timeline` and `now` did
  not return, and `--since`/`--until` of that date read the day before — the
  latter whatever `day_start_hour` is. No regular clock change skips the
  default of 4, so other figures are unchanged.
- **Asked during the first second of a day, `timeline`, `report` and `today`
  now cover that day** instead of naming the one before as their last.

## [0.8.0] - 2026-11-19

### Added

- **`timeline --last-month` and `report --last-month`** cover the whole of the
  previous month, from the start of its first logical day to the start of the
  current month's. The current month is `--month`'s, so just after midnight on
  the 1st (before `day_start_hour`) it is the month before last. Neither month
  flag can be combined with the other or with `--since`, `--until` or `--days`.

## [0.7.0] - 2026-11-19

### Added

- **`timeline --month` and `report --month`** cover the current month, from the
  start of its first logical day through now. The month follows the logical day,
  so at 02:00 on the 1st (with `day_start_hour = 4`) the previous month is still
  the current one. `--month` refuses to be combined with `--since`, `--until` or
  `--days` rather than letting one of them win.

### Changed

- `make package` runs `govulncheck ./...` first (`make vuln`) and stops on a
  finding, so a release cannot be built past one.

## [0.6.0] - 2026-11-12

### Changed

- **`report` and `today` total from the read `timeline` uses**, cut to the
  window ([ADR 0005](docs/en/adr/0005-report-reads-what-timeline-reads.md)). They
  read only the samples inside their window, so at its first and last minutes
  they could differ from `timeline` by a brief visit (up to 2 minutes) or a
  no-input stretch (up to 10) — the residual ADR 0003 and 0004 had accepted. The
  two now agree about every instant.
- With that, `report` / `today` count every second of a window the record covers:
  a sleep straddling the start of the window is away from the start (it used to
  be counted from the first sample inside), a past day totals 24 hours, and a day
  spent wholly asleep appears in `days` as a day of away. On a machine that never
  sleeps almost nothing moves (checked on 125 days: operating and present
  identical, away up by 6 seconds).
- `report`'s `sample_count` counts `[since, until)`, as `timeline`'s does. A
  sample exactly at `until` used to be counted by both of two adjacent windows.

### Fixed

- A window inside a long break in the record — the machine off for a week — is
  counted as away, whatever window it is asked with. The read reaches a fixed
  span either side of the window; inside a longer break it found no sample, so
  the day counted nothing when asked for alone and 24 hours of away when asked
  for with a wider window. The read now carries the sample before it and the one
  after it.
- `timeline` and `now` give what the whole record gives where a break in the
  record used to cut the read short: a read ending inside a break sees the away
  after its last sample (a trailing idle or visit is then the absence), and a
  read whose head follows a long break sees the away before its first run (a
  brief first touch is then a visit, not the start of the session). A record
  with no break longer than 48 hours reads as before.
- `--until` the day before `--since` is an error. It made an empty window whose
  reported end preceded its start.
- `idle_before_away_minutes` and `brief_visit_minutes` are limited to 48 hours,
  `max_gap_seconds` to a day and `interval_seconds` to a third of that. Longer
  values reached past what a command reads, so a day's figures changed with the
  window asked for.
- `timeline`, under a range with no samples, no longer asks whether the daemon
  is running: the machine may simply have been asleep.
- `--until <today>` no longer reads samples stamped after now. The hold at the
  present was skipped when `until` lay in the future, which it does for today.
- Under a report with no samples but with away counted, the hint no longer asks
  whether the daemon is running.

## [0.5.0] - 2026-11-11

### Changed

- **A touch between two absences is no longer work.** Activity of at most
  `work.brief_visit_minutes` (new, default 2) with an away of at least
  `break_minutes` on both sides is aggregated as away. Thirty seconds at the
  keyboard three hours after leaving used to turn those three hours into a break
  inside the session and move the session's end to the touch; a minute at the
  machine between two nights was a working day of its own. **History re-derives
  and its numbers change**: on the record this was designed against (125 days)
  57 such runs, 72 minutes in all, stop being work, four sessions that stood
  alone disappear, a session ends earlier in two places, and there are fewer
  breaks. Work done in two minutes or less between two breaks goes with them.
  Set `brief_visit_minutes = 0` for the previous numbers. See
  [ADR 0004](docs/en/adr/0004-brief-visit.md).
- At the live edge, `now` shows a session resumed (or begun) by such a touch and
  withdraws it once the absence after it has reached `break_minutes`.

### Added

- `timeline --json` publishes `brief_visit_seconds` in its header (0 when the
  rule is off). `doctor` prints the resolved setting.

### Fixed

- **`timeline --until <a past day>` no longer cuts a session at the end of that
  day.** The read stopped at `until`, so a session still running there came out
  short and the day's end and active time depended on the `--until` it was asked
  with (one day measured 8.9 h asked for alone and 18.6 h asked for with the two
  days after). The read now runs on to where such a session ends; the days
  emitted are unchanged. A window ending now — `--days N`, which the GUI uses —
  was never affected.

- **A misspelt config key is an error.** An unknown key used to be skipped, so
  `brief_visit_minute = 0` left the rule on at its default without a word.
- On a fresh install — or for a window before recording began — `now` and
  `timeline` no longer print "awake without a break for longer than 336h" after
  seven queries. A stream whose first sample is activity has no break to find;
  the widening read now stops when it finds nothing earlier.
- A sample stamped in the future (the clock was set back) no longer reads as
  "recording", and a read for now no longer includes it.
- `status --json` publishes `daemon_status_error` when the daemon's state could
  not be determined, instead of reporting it as not loaded.
- Time is attributed to the right hour of day where the clocks change part-way
  through an hour (Pacific/Chatham, at :45); a piece used to span two local
  hours there.
- `now`'s "no work session" line says "in at least the last Nh": the read may
  have gone further back than N looking for a break.
- **`report` and `today` no longer hang when clocks fall back.** The split at
  local hour boundaries rebuilt each hour from its calendar fields; in the hour
  that happens twice when summer time ends, that resolved to the first
  occurrence and the split never advanced. Any zone with summer time was
  affected on that night; a zone without one (Asia/Tokyo) was not.
- Config durations large enough to overflow (`idle_before_away_minutes` and the
  other minute and second keys past about a year) are rejected instead of
  silently reading as "off", and `active_threshold_seconds = NaN` / `Inf` is
  rejected instead of classifying no sample as operating.

## [0.4.0] - 2026-11-11

### Changed

- **No input just before an absence now counts as the absence.** Leaving the
  desk does not turn the display off, so the stretch between the last input and
  the display-sleep timer firing was recorded as *present* and counted as active
  time — the limitation RFP §7 documented. A present of at most
  `work.idle_before_away_minutes` (new, default 10) that is directly followed by
  an away lasting at least a minute is now aggregated as away. A longer one (a
  video or a call holding the display awake) and one after which the display
  came back within a minute are left alone. Raw samples are untouched, so
  **history re-derives and its numbers change**: on the record this was designed
  against (125 days, display sleep at 10 minutes) present fell by 21% and active
  time by 8.5%; breaks begin and working days end about ten minutes earlier; and
  more absences reach the break threshold. Set
  `idle_before_away_minutes = 0` for the previous numbers. See
  [ADR 0003](docs/en/adr/0003-idle-before-away.md).
- At the live edge, `now`'s open session has its `end` and active time move back
  by up to that limit once the display has been off for a minute, and a session
  that consisted only of a display lighting with no input is withdrawn.
- `report` / `today` and `timeline` / `now` derive from one segment list
  (`aggregate.Segments`) instead of two copies of the same attribution.

### Added

- `timeline --json` publishes `idle_before_away_seconds` in its header (0 when
  the rule is off). `doctor` prints the resolved setting.

## [0.3.1] - 2026-09-21

### Fixed

- **`make verify-release` now fails closed.** Its last block chained unzip, the
  packaged binary's `--version` and `spctl` with `&&` and ended the whole chain
  in `|| true`, so a zip that did not unpack or a binary that did not run exited
  0 and the upload proceeded. Each step is now judged on its own, the packaged
  binary's `--version` must contain the tag being released, and only the
  informational `spctl` line may be ignored. Matches the org template
  (CONVENTIONS.md §Code Signing → Verifying a release).

- **On a Mac kept awake for more than two days, sessions could be reported a
  whole day later than they were.** The derivation read a fixed 48 hours before
  the window, which holds one session but not a chain of them: each is cut at a
  day boundary and the next begins there, so a read that started mid-chain cut
  its first session a day late and shifted every session after it. The read now
  widens until it reaches a real break (a gap of at least `session_gap`), up to
  14 days, and says on stderr when that cap is reached.

## [0.3.0] - 2026-09-17

### Added

- **`work.day_boundary`** chooses what a logical day boundary does to a session
  running across it. `"session"` (default, unchanged) files the session whole
  under the day it started in; `"strict"` ends it at the boundary, so each day is
  credited exactly the work that fell inside it — the rule for a workplace whose
  working day is defined for you. See
  [ADR 0002](docs/en/adr/0002-configurable-day-boundary.md).
- **`carried_in` / `carried_out`** on every session and day in
  `timeline --json`, and `carried_in` on `now --json`'s session: whether that end
  is a boundary cut rather than a real start or finish. Set in `"session"` mode
  too, for the backstop cut at the second boundary. The human `timeline` prints
  `continues from previous day` / `continues into next day`, and states the
  `day_boundary` rule in its header when it is not the default.
- `timeline --json` publishes `day_boundary`; `status --json` publishes
  `day_start_hour` and `day_boundary`; `doctor` prints the mode and what it means.

### Fixed

- **A day boundary landing exactly between two segments was never applied.** The
  cut was only looked for *inside* a segment, so a state change — or a `max_gap`
  split — falling exactly on the hour slipped through, and the missed boundary
  stayed the session's limit, which is never reached again. Under the default
  rule this let ADR 0001's backstop miss its cut entirely: a Mac held awake could
  produce one session of unbounded length instead of one bounded at two logical
  days. Whether it happened at all depended on the phase of the daemon's sampling
  tick against the hour, so it failed silently and intermittently.
- **`timeline` now reads the sample stream from before the window it displays**
  (`since − (48h + session_gap)`), so the oldest day of a `--days N` range is
  derived from the whole session it belongs to. `sample_count` still counts only
  the samples inside the range.

### Changed

- Nothing else, unless you set `work.day_boundary = "strict"`. The default keeps
  ADR 0001's attribution, so existing history reads exactly as before. Both modes
  derive from the same raw samples: switching re-reads all recorded history,
  with no migration.

## [0.2.1] - 2026-07-12

### Changed

- **`LICENSE` is now bundled** in the release archive alongside `README.md`,
  per `nlink-jp/.github` CONVENTIONS.md §Release Archive Standard.
- **darwin code-signature identifier** is now the canonical `active-lens`
  (previously the build-time `active-lens-darwin-arm64`).

Packaging-only release; no change to the binary's behaviour.

## [0.2.0] - 2026-07-10

### Changed

- **Work days are now derived from sessions, not from calendar midnight.** A
  *session* is an unbroken stretch of work, ended by an away span of at least
  `work.session_gap_minutes` (default 4h). A session is never split at midnight;
  it is filed whole under the **logical day** it started in, which begins at
  `work.day_start_hour` (default 04:00). See
  [ADR 0001](docs/en/adr/0001-session-based-day-attribution.md).
- `report`'s day buckets and `today` follow the logical day. `hour_of_day` keeps
  wall-clock hours.
- **BREAKING (`timeline --json`)**: each day gains `day_start_unix`, `sessions`
  and `blocks`; the payload root gains `session_gap_seconds` and
  `day_start_hour`. `segments` now covers only the spans inside a day's sessions,
  so overnight sleep is no longer emitted. `work_end` may fall on the next
  calendar day.

### Added

- `active-lens now [--json]` — the session you are in right now: start, end,
  active split, breaks, `open` / `paused`, and the logical day's total. A
  session's start never changes; only `open` flips, once an absence passes the
  session gap.
- `active-lens timeline --days N` — resolves the last N logical days, so a
  consumer never has to reimplement the day boundary.
- Config `work.session_gap_minutes` (default 240) and `work.day_start_hour`
  (default 4; `0` for calendar days). A session gap at or below `break_minutes`
  is rejected, since every break would otherwise end its own session.

### Fixed

- Work that ran past midnight reported the next day's `work_start` as `00:00`,
  and the previous day's `work_end` as `00:00`.
- A night's sleep between two days' work was counted as a **break**, corrupting
  `span_seconds`, the break count, and the break totals — 6h 27m of sleep in
  real recorded data.

## [0.1.0] - 2026-07-09

### Added — Phase 1 (CLI engine)

- Content-free activity sampling on macOS via CoreGraphics (cgo): seconds since
  last input, display power, screen lock — no keystrokes, coordinates, or app
  identity are ever read.
- Three-state classification: **operating** / **present** / **away**.
- Resident sampling daemon (`active-lens daemon`) writing raw `(ts, state)`
  samples to a pure-Go SQLite database.
- Pure interval-attribution aggregation, split across day and hour-of-day
  buckets; gaps beyond `max_gap` are credited to *away* (system asleep).
- **Work-log timeline** (`timeline`): reconstructs per-day contiguous state
  spans and derives the work session — start, end, and breaks (away spans of at
  least `work.break_minutes`, default 10; operating and present both count as
  "at the machine"). Dense day series (every calendar day in range, empty days
  included) with a `--json` payload for the GUI.
- Commands: `today`, `timeline`, `report` (`--since`/`--until`/`--json`),
  `export` (`--format csv|json`), `status` (with `--json` for the GUI),
  `doctor`, `install`, `uninstall`, `version`.
- Config `work.break_minutes` (default 10) for the timeline break threshold.
- launchd LaunchAgent integration for login-time auto-start (resident daemon:
  `RunAtLoad`+`KeepAlive`, no `StartInterval`).
- `config.toml` for sampling interval, active threshold, gap cap, and DB path
  (minimal hand-rolled parser, no external dependency).

[Unreleased]: https://github.com/nlink-jp/active-lens/compare/v0.9.0...HEAD
[0.9.0]: https://github.com/nlink-jp/active-lens/compare/v0.8.0...v0.9.0
[0.8.0]: https://github.com/nlink-jp/active-lens/compare/v0.7.0...v0.8.0
[0.7.0]: https://github.com/nlink-jp/active-lens/compare/v0.6.0...v0.7.0
[0.6.0]: https://github.com/nlink-jp/active-lens/compare/v0.5.0...v0.6.0
[0.5.0]: https://github.com/nlink-jp/active-lens/compare/v0.4.0...v0.5.0
[0.4.0]: https://github.com/nlink-jp/active-lens/compare/v0.3.1...v0.4.0
[0.3.1]: https://github.com/nlink-jp/active-lens/compare/v0.3.0...v0.3.1
[0.3.0]: https://github.com/nlink-jp/active-lens/compare/v0.2.1...v0.3.0
[0.2.0]: https://github.com/nlink-jp/active-lens/compare/v0.1.0...v0.2.0
[0.1.0]: https://github.com/nlink-jp/active-lens/releases/tag/v0.1.0
