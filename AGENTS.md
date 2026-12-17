# AGENTS.md — active-lens

## What it is

macOS CLI that records how long you actually operate your Mac and visualizes it,
recording only that input happened (never *what*). Idle/display/lock signals are
polled from CoreGraphics; each moment is classified operating / present / away.
Sibling GUI (Swift menu bar) is a separate Phase-2 repo. **darwin/arm64 only.**

## Build / test / run

```sh
make build     # -> dist/active-lens  (NEVER `go build` directly; CGO_ENABLED=1)
make test      # go test ./...
make vet       # go vet (darwin/cgo) + CGO_ENABLED=0 GOOS=linux vet (stub check)
make package   # zip + notarize the darwin/arm64 release asset
make vuln            # govulncheck over the build; `make package` runs it first and stops on a finding
make verify-release  # gate: .notarized marker + freshness (run before upload)
```

Version is injected from `git describe` via `-ldflags -X main.version`.

## Layout

```
main.go                 version wiring -> cmd.Execute
cmd/                    dispatcher + subcommands
  cmd.go                Execute(): command routing + usage
  commands.go           daemon/now/today/timeline/report/export/status/doctor/install/uninstall
  report.go             the range flags + human formatting
  mcp.go                mcp: wires internal/mcpserver to stdio
core/
  signal/               cgo CoreGraphics bridge behind the Sampler interface
    signal_darwin.go     the cgo impl (idle/display/lock)
    signal_other.go      non-darwin stub (ErrUnsupported)
  activity/             State enum + pure Classify(snapshot, threshold)
  sampler/              resident daemon loop (injectable sampler/recorder/clock)
  store/                SQLite (modernc.org/sqlite, pure-Go) raw sample store;
                        view.go = View, the read-only way in for the MCP server
  aggregate/            PURE interval attribution -> Totals / ByDay / ByHourOfDay;
                        timeline.go = Segments -> Sessions -> per-logical-day
                        DayTimeline (work markers, breaks, blocks);
                        Params.DayBoundary picks where a session is cut;
                        Segments is the ONE attribution every aggregation reads
                        (idle before a lasting away -> away, ADR 0003; a
                        brief visit between two breaks -> away, ADR 0004)
  query/                what now/report/timeline ask, for the CLI and the MCP server:
                        window.go (logical days, months), read.go (Samples, the
                        widening read), report/timeline/now.go (BuildX; the JSON
                        tags are the --json contract with the GUI)
  config/               minimal hand-rolled TOML (no external dep)
  platform/             config/data paths + launchd LaunchAgent scheduler
internal/mcpserver/     the four read-only MCP tools + usage.md, their manual
```

## Design invariants / gotchas

- **Privacy is the point.** Only elapsed-idle (a number) and two presence
  booleans are read. Never add anything that captures key codes, coordinates,
  window titles, or app identity, and never add network access.
- **Raw samples are the source of truth.** Thresholds and the gap cap are applied
  at aggregation time, so history can be re-aggregated. Do not pre-bucket on write.
- **Sessionize before bucketing, never after.** `Sessions()` runs on the raw
  segment stream; only then is each session filed under a logical day. Deriving
  work markers *after* a day split is the bug ADR 0001 removes: it pins
  `work_start`/`work_end` to 00:00 and turns a night's sleep into a "break". See
  `docs/en/adr/0001-session-based-day-attribution.md`.
- **Two attribution rules, one code path.** `work.day_boundary` decides where
  `Sessions()` cuts: `session` (default) only at the second boundary after the
  start — the backstop below — and `strict` at every boundary, for a workplace
  whose day is defined for the user. Both go through `Params.cutAfter`; do not
  grow a second derivation. A cut end is marked `CarriedIn`/`CarriedOut` so a
  boundary is never mistaken for a real start or finish, in either mode. See
  `docs/en/adr/0002-configurable-day-boundary.md`.
- **The boundary falls between segments as often as inside one.** A state change
  or a `max_gap` split landing exactly on the hour leaves no segment straddling
  it. `Sessions()` therefore cuts on `!seg.Start.Before(limit)` as well as on a
  straddling segment; testing only the straddle leaves `limit` behind at a
  boundary that is never reached again, and the session then runs to the next
  long absence. Whether it bites depends on the sampling tick's phase, so it
  fails silently — the regression tests pin several phases on purpose.
- **A derivation reads further back than it displays, and widens until it finds
  a break.** `timeline` and `now` both go through `query.Samples`, which
  starts at `since - Lookback(cfg)` (48h + session_gap) and keeps widening by
  48h until the stream begins after an away span of at least `session_gap`
  (`aggregate.StartsAfterABreak`), capped at `MaxLookback` (14 days, and the cap
  is reported on stderr, or in the MCP answer's `note`). `BuildTimeline` emits only in-range days and counts
  only in-range samples. Querying exactly `[since, until]` makes a window's
  oldest day disagree with the same day in a wider window.
  - **48h + session_gap is enough for one session and not for a chain of them.**
    That bound is what this entry used to claim was provably sufficient. A
    session is cut at the *second* day boundary after its first active segment,
    so a read that begins one logical day later than the real start cuts a day
    later — and every session after it is shifted by that day. Measured on 120h
    of unbroken activity: from a window offset of 71.5h onwards the window's
    session came out `09-13 05:00 → 09-15 05:00` where the whole stream gave
    `09-12 05:00 → 09-14 05:00`. A Mac kept awake for more than two days is all
    it takes. `query.TestSamplesForWindowDoNotDependOnWhereTheReadBegins` sweeps
    the phases, because which ones bite depends on where the read lands in the
    day.
- **Every aggregation reads `aggregate.Segments`.** Totals (`Range` / `ByDay` /
  `ByHourOfDay`) and the work log (`Sessions` / `Timeline`) used to attribute
  separately; a rule added to one would have made `report` and `timeline`
  disagree. The exception is deliberate: `StartsAfterABreak` reads
  `rawSegments`, because the head of a read truncates a present, and a truncated
  present re-counted as away can fuse into a session gap that is not there.
- **`query.Samples` reads past `until` as well as before `since`.** A session
  is filed whole under the day it began, so a read that stopped at `until` cut a
  session still running there and made a day's figures depend on the `--until`
  asked for. The rules that look at the away *after* a span need that read too.
  `report` / `today` use the same read (ADR 0005): they clip the segments to the
  window and total them, so the two families cannot disagree about an instant.
  The read also carries one neighbour sample on each side, so a recording gap
  longer than the read is an interval between two samples and becomes away; the
  one in front is added as an away marker, because with its own state it opens a
  sliver of a session that `now` would show, and only when another sample was
  read, because alone it would be the sample `now` reports the state of.
  The yardstick for any change here is `TestReadsGiveWhatTheWholeRecordGives`:
  what a command derives for a window must equal the derivation over every
  sample. "Unchanged from the previous read" is the wrong test — the previous
  read was wrong wherever the record has a break longer than the read.
- **Rule limits and `max_gap` are capped at what a read can honour**
  (`maxRuleMinutes`, `maxGapSeconds` in `core/config`). A reach longer than the
  48-hour read makes a day's figures depend on the window asked for.
- **The hour split walks UTC quarter-hours** (`nextHour`). Rebuilding an hour
  from its calendar fields hung when clocks fall back (the repeated hour resolves
  to its first occurrence), and stepping a whole hour mis-bucketed where clocks
  change part-way through an hour (Chatham, at :45). Every offset in use is a
  multiple of fifteen minutes, so every local hour start and clock change falls
  on a quarter.
- **`--month` is the logical day's month** (`query.ThisMonth`), and
  `--last-month` is the one before it (`query.LastMonth`, built from
  `ThisMonth`'s start so the two never disagree about "current"); both go
  through `monthWindow`. It starts at
  `day_start_hour` on the 1st and takes its month from `LogicalDayStart(now)`,
  not from the wall clock: before `day_start_hour` on the 1st the previous month
  is still current. Range resolution stays in the CLI, so the GUI never does date
  arithmetic (ADR 0001); `--month` refuses `--since` / `--until` / `--days`
  rather than letting one win; `--last-month` likewise, and the two refuse each
  other.
- **A day boundary comes from `aggregate.DayStart` / `AddDays`, never from
  `time.Date` or `AddDate`.** Where the clocks skip `day_start_hour`, `time.Date`
  answers an hour off, possibly in the day before; `boundaryAfter` then found
  itself and `timeline` never returned. Nor is the date of a day's first instant
  its name (Greenland skips 23:00 to 24:00): ask `LogicalDate`. The same goes for reading a date: parse
  it without a zone (`query.ParseDay`), since midnight may not exist there.
- **The MCP server only reads** (ADR 0006). It goes through `store.View`, never
  `store.Open` (which creates, migrates and chmods), and takes no signal. It
  opens the config and the DB per call. A new tool error needs a code in
  `codes.go` and a row in `usage.md`; `usage_test.go` holds the two together,
  with every argument and answer field. Durations are seconds and times RFC 3339
  there: the CLI's `HH:MM` drops the date a session ran into.
- **An unknown config key is an error.** A misspelt key used to be skipped,
  leaving a rule on at its default when the user had written it off.
- **`present` never times out.** `Classify` returns `present` for as long as the
  display is on and the machine unlocked, so a Mac held awake emits an activity
  run that never ends on its own. That is why `Sessions()` has a backstop: under
  `day_boundary = session` a session may cross at most one logical day boundary.
- **A now-session's `start` is never provisional — for a session that had
  input.** At the live edge `open` changes once an absence passes `session_gap`,
  and (ADR 0003) the idle before an away is re-counted once that away has lasted
  a minute: the session's `end` and active time move back by up to
  `idle_before_away`, and a session made only of a display lighting with no
  input is withdrawn. Likewise (ADR 0004) a session made only of activity of at
  most `brief_visit` is withdrawn, and an open session's `end` can move back to
  before such a visit, once the away after it reaches `break_minutes`. Nothing
  else may move a boundary retroactively — the menu bar displays that start
  time. Under `day_boundary = strict` the day boundary opens a *new* session at a known
  instant; that is a new start, not a moved one.
- **cgo is confined to `core/signal`.** SQLite is pure-Go on purpose; keep it that
  way so the rest of the tree builds/vets without a C toolchain. The `_other.go`
  stubs exist so `GOOS=linux` vet stays green.
- **Resident daemon, not `StartInterval`.** The cadence is sub-minute; launchd
  keeps one long-lived process alive (`RunAtLoad`+`KeepAlive`). System sleep
  freezes it, producing a sample gap that aggregation attributes to *away*.
- **`away` wins classification** — a locked or display-off machine is away even
  with a fresh idle counter. Verified live: display sleep → `displayAsleep=true`
  → away.
- Store files are owner-only (dir 0700, db 0600); the DB holds personal timestamps.

## Status

Phase 1 (CLI engine) complete: `make build`/`make test`/`make vet` green,
end-to-end verified (daemon records → report/export). Phase 2 is the Swift menu-bar
GUI (`nlink-jp/active-lens-gui`), which bundles a signed copy of this CLI — a
change to the `--json` payloads is only visible in the GUI once that copy is
rebuilt. See `docs/ja/active-lens-rfp.ja.md` for the full plan.
