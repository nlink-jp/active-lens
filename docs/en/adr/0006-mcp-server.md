# ADR 0006 — Let an agent read the time spent and the work log (the `mcp` subcommand)

| Item | Value |
|-------|-------|
| Status | Accepted (2026-12-17) |
| Date | 2026-12-17 |
| Binds | active-lens |
| Decision makers | nlink-jp maintainers |
| Triggered by | The user's request (2026-12-17): let agents read the activity state and the work log |

## 1. Context

The record can be read only through the CLI's `--json` and the menu-bar GUI. For
an agent that means running a shell, with no say in how large the answer is.

Measured on the author's own data (2026-12-17, v0.8.0):

| Call | Size |
|---|---|
| `now --json` | 398 bytes |
| `report --month --json` | 5.6 KB |
| `timeline --days 7 --json` | 115 KB |
| `timeline --last-month --json` | 1.2 MB |
| The same month, sessions and breaks only | 22 KB |

Most of `timeline` is the fine-grained state spans (`segments`), which alternate
every few minutes and are there for the GUI to draw. Sessions and breaks are
enough for "when did work begin, when was there a break".

Facts that bear on the design:

- `store.Open` creates the directory and the DB, adds the schema and changes the
  permissions. It cannot serve a reader.
- The user can change `storage.db_path`. `Open` puts the path into the
  connection string as it is, so in a path with a `?` the rest is read as
  options and the DB is created elsewhere.
- The age of the last sample says whether recording is running (`now`'s
  `recording`). Asking launchd answers "not running" wherever launchd cannot be
  asked.
- Resolving the period, reading beyond both its ends (`samplesForWindow`) and
  building the answers live in `cmd`.

## 2. Decision

### 2.1 An `mcp` subcommand in the existing binary

`active-lens mcp` speaks MCP over stdio. The protocol is nlink-jp/mcp's and the
tool conventions are nlink-jp/mcptool's (organization ADR-030, ADR-031). It
hands over no files, so it takes no `work_dir` (organization ADR-021). It uses no
network; the invariant "never add network access" stands.

### 2.2 Read only

The server opens the DB read-only. It does not touch the measuring signals
(idle, display, lock). `install`, `uninstall` and `export` are not tools.

- With no DB, or one without any table, it creates none and answers `no_data`.
- With a `-wal` it opens with `mode=ro`, without one with
  `mode=ro&immutable=1`. The latter creates no file beside the DB and works in a
  sandbox that forbids writing. With the former SQLite makes a `-shm` where there
  is a `-wal` without one (a copied pair, say). The DB itself does not change.
- A DB that is a symlink is first resolved to the file it leads to. SQLite keeps
  the `-wal` beside that file; looking beside the link would miss the latest
  samples, not yet in the DB.
- After an `immutable` read it looks again at the DB's size and modification
  time and at whether there is a `-wal`. If anything changed it drops the result
  and reads again; after three times it answers `store_unreadable`.
- The queries of one call run in one read transaction on one connection, waiting
  at most 5 seconds. A failed `immutable` read is likewise repeated if the DB
  changed, and answered with `store_unreadable` if it did not.
- The DB and the config are opened and closed for each call, so a changed
  setting counts from the next one.

### 2.3 Four tools

All carry `readOnlyHint`. Times are RFC 3339 with an offset: the CLI's bare
`HH:MM` loses the date once a session crosses midnight. Durations are seconds.
Dates and hours are counted in this Mac's local time. Arguments limited to a set
of values are checked in the server too.

**`get_usage`** — no arguments. The manual: arguments, answers, the error table,
what the states mean and how days are counted. So that it is not taken for "the
time the Mac was used", the description says in its first sentence that it is the
manual, not the time spent, and that the current state is `get_now`.

**`get_now`** — the current state.

- No arguments. The answer holds the state (`operating`, `present`, `away`),
  whether recording is running, the time of the last sample, the session, and
  the total of its day.
- The session is the **latest** one and is returned even when it is over. It
  always carries `open` (still going) and `paused` (still going, but away right
  now), and the description says that with `open` false it is not the current
  session. It also holds its start, the last activity, the operating and present
  seconds, the breaks, and `carried_in`.
- When recording has stopped, `note` says so and how to check with
  `active-lens status`. The state is then the last sample's, not the current one.
- Two days or more after a stop, no sample is left in the range that is read. The
  state and its time then come from the last sample in the DB, and the session is
  `null`.

**`get_report`** — totals of a period.

- Arguments: `since` and `until` (`YYYY-MM-DD`, both included), or `period`
  (`today`, `this_month`, `last_month`). By default the last 7 days; with `until`
  alone, the 7 days up to it. `period` together with a date, an `until` before
  `since`, and a `since` in the future are `invalid_arguments`. An `until` after
  today is read as today.
- Answer: the totals of the period, per day and per hour of the day (24 entries),
  the resolved period (the dates and the instants they stand for), and how far
  the record reaches (`record`: the first and last sample and whether recording
  is running). As in the CLI, days before the first sample and after the last are not
  among the days. Time between them without samples counts as away; whether the
  Mac slept or recording was stopped cannot be told, and the manual says so. When the period reaches back before the record begins, or recording has
  stopped, `note` says so, so that "nothing recorded" is not read as "did not
  work".
- At most 366 days per call.

**`get_timeline`** — the work log, day by day.

- Arguments: as for `get_report`.
- Answer: for every day of the period (one without activity comes back with
  `has_work: false`) its start and end, the operating and present seconds, the
  sessions and the breaks in them, and the marks of an end cut at a boundary
  (`carried_in`, `carried_out`). Further the settings it was derived under
  (break, session gap, start of the day, boundary rule, the two re-counting
  rules), the resolved period, and how far the record reaches. `segments` and
  `blocks` are not returned.
- At most 31 days per call.

A longer period is refused with `range_too_large` and the advice to ask in
parts; the period alone reaches every day. The warning the CLI prints to stderr
when it went back 14 days without finding a break is put into `note`.

### 2.4 Error codes

Beside mcptool's `invalid_arguments` and `internal_error` (no argument is
required, so `missing_argument` never comes):

| Code | When | Remedy |
|---|---|---|
| `no_data` | There is no DB, or not one sample in it | Start recording with `active-lens install` |
| `store_unreadable` | It cannot be opened or read, or kept being written to | Check permissions and the sandbox, or call again |
| `config_invalid` | The config cannot be read | Check with `doctor` |
| `range_too_large` | Over the number of days of §2.3 | Ask in parts |

A test holds the manual's table to the constants in the code.

### 2.5 The same computation as the CLI

Resolving the period, `samplesForWindow` and the building of `now`, `report` and
`timeline` move from `cmd` to `core/query`, which both the CLI and the server
call. `internal/mcpserver` holds only the reading of the arguments, the shape of
the answers and the error codes. The CLI's `--json` is a contract with the GUI
and does not change.

### 2.6 Defects fixed along the way

The path given to `store.Open` becomes an escaped `file:` URI (the `?` of §1),
through the same function the read-only opening uses. In a commit of its own.

Two more turned up while implementing, each fixed in its own commit:

- On a day whose `day_start_hour` daylight saving skips, the day boundary landed
  an hour off. In zones that skip midnight the search for the next boundary kept
  finding the same instant, so `timeline` and `now` never returned, and a date
  given as an argument was read as the day before. Boundaries now come from
  `aggregate.DayStart` alone, and a day's name from `aggregate.LogicalDay` rather
  than from the date of that instant (where 23:00 is skipped, a day beginning at
  23 begins on the next date).
- Asked during the first second of a day, the period named the day before as its
  last.

## 3. Where the information goes

The server does not communicate. But through the agent its answers reach the
provider of the model that agent uses. They are a record of personal conduct:
**when somebody sat down at their desk and when they left it**. Until now the only
ways off the machine were the user's own `export` and a `db_path` in a synced
folder.

An answer also carries when the record begins and ends, and `config_invalid` the
path of the config file.

The README's privacy section therefore says:

- Nothing changes unless `mcp` is registered.
- Once registered, the times and totals of whatever range the agent reads reach
  the model's provider.
- Keys, coordinates and app names do not, since they are never recorded.

Which tools may be called, and whether to ask first, is decided by the agent's
permission settings.

## 4. Order of work and completion

1. The fix of §2.6 — with a test that fails before it.
2. The move to `core/query` — on the same DB the CLI's output is byte-identical
   before and after (compared at a fixed time).
   `TestReadsGiveWhatTheWholeRecordGives` passes as it is.
3. The read-only opening — the tests below pass.
4. The `mcp` subcommand and its tools — the tests below pass, and on real data
   the answers equal the CLI's `--json` (seconds exactly, times as the same
   instant).
5. README (English and Japanese), CHANGELOG, AGENTS.md. The README shows how to
   register. The English version of this ADR (`docs/en/adr/`) is made from the
   approved Japanese one and goes into the same commit.
6. One independent verification of the implementation against this ADR and one of
   the fixes it leads to. The release comes after.

Main tests:

- After a read the DB's bytes are unchanged and no file appeared beside it. It
  reads in a directory that forbids writing. While the daemon writes, what is
  still in the `-wal` is not missed.
- Exactly 31 and 366 days pass and one more is refused; the count holds across a
  clock change.
- With recording stopped, `get_now` does not claim the state to be current.
- Within one server, a setting changed between two calls counts in the next
  answer.
- `tooltest.ProbeMatrix` (old and new clients) and `SchemaContract`.

## 5. Consequences

- nlink-jp/mcp and mcptool join the dependencies. cgo stays confined to
  `core/signal`.
- The GUI needs no change.
- It is not listed in `mcp-tactics`: it has no bearing on whether the party under
  investigation can notice (organization ADR-027).

## 6. Alternatives considered

| Alternative | Why not |
|---|---|
| Return `timeline --json` as it is | 1.2 MB for a month, most of it spans for drawing |
| Let an argument ask for `segments` | No use for it has been shown; `export` exists if one is |
| Also return launchd's state | Answers "not running" wrongly wherever launchd cannot be asked; the age of the last sample is enough |
| A new MCP server over all three lens tools | It would copy each tool's rules from outside, and ask a user of one to install three |
| Return totals only, no times | Less of the personal record gets out, but the work log that was asked for cannot be read. A user who does not want it out can refuse `get_timeline` in the agent |
