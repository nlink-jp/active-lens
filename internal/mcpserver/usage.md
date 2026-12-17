# active-lens MCP — manual

This server reports **when this Mac was operated and for how long**. It reads
the record the active-lens daemon keeps, and nothing else: it never writes a
file, takes a sample or uses the network.

This page is the manual. The time spent is in the tools below.

| Question | Tool |
|---|---|
| Is the user at the Mac now? Since when? | `get_now` |
| How long did they work this week, this month? At which hours? | `get_report` |
| When did each day begin and end? Which breaks? | `get_timeline` |

## What is recorded

One of three states, every few seconds:

- `operating` — there was keyboard or pointer input.
- `present` — the display is on and unlocked, but there is no recent input:
  reading, watching, a call.
- `away` — the display is off, the screen is locked, or the Mac is asleep.

`active` is operating plus present. **What** was done, and in which app, is not
recorded. Time at another device, or away from the Mac, does not show: do not
read "away" as "not working".

## Days and sessions

A **day** begins at `day_start_hour` (04:00 by default), not at midnight, in
this Mac's local time. At 01:00 it is still the day before.

A **session** is one stretch of activity. An absence of `break_threshold_seconds`
or more inside it is a **break**; one of `session_gap_seconds` (4 hours by
default) ends it.

`get_timeline` files a whole session under the day it **started** on, while
`get_report` counts every second on the day it **fell** on. The two differ for
a day whose work ran past its end. With `day_boundary: "strict"` a session is
cut at the day's end, and they agree.

`carried_in` and `carried_out` mark such a cut: a start with `carried_in` is
the day's boundary, not a moment anybody sat down at.

## Is the record complete?

- `recording` — whether a sample arrived recently, so the daemon is at work.
- `note` — there when something is missing from the figures: samples no longer
  arrive, the period reaches back before the record begins, or the Mac has
  been awake so long that the start of the work was not looked for further
  back. Pass it on to the user.

Time between two samples that lie far apart counts as `away`. Mostly the Mac was
asleep or off; but recording may have been stopped while it was in use, and
nothing tells the two apart. So a whole day of `away` may be a day that was not
recorded. Time before the first sample and after the last counts as nothing.

This server cannot start recording. The user does, in the ActiveLens app or
with `active-lens install`.

## Tools

Unknown arguments and values outside a listed set are refused, not ignored. An
empty string counts as an argument left out.
Times are RFC 3339 with an offset. Durations are whole seconds.

### `get_usage`

This manual. No arguments. It needs no record.

### `get_now`

No arguments. Answer:

- `at` — the time of the answer.
- `state` — the last state recorded, at `last_sample_at`. It is the current one
  only when `recording` is `true`.
- `session` — the **latest** session, or `null` when there is none within the
  last two days. When `open` is `false` it is over: do not present it as the
  current one. When `paused` is `true` it is open but the user is away right
  now — a break, or the end of the day; nothing can tell yet. When `recording`
  is `false`, neither is known: they only say how long ago the last activity was. Further: `start`,
  `last_active_at`, `active_seconds`, `operating_seconds`, `present_seconds`,
  `carried_in`, and `breaks` (`start`, `end`, `seconds`).
- `day` — the day the session is filed under (`date`) and its `active_seconds`
  over all its sessions. Without a session, today.

### `get_report`

Totals. Arguments, all optional:

- `since`, `until` — the first and the last day, `YYYY-MM-DD`, both included.
  Without `since`, the 7 days ending at `until`. Without `until`, through now.
- `period` — `today`, `this_month` (from its 1st through now) or `last_month`,
  in place of `since` and `until`.

At most 366 days. Answer:

- `since`, `until` — the days covered. `from`, `to` — the instants they cover;
  `to` is now when the last day is today. `tz`.
- `total` — `operating_seconds`, `present_seconds`, `away_seconds`.
- `days` — the same per day, with `date`. A day that lies wholly before the
  first sample or after the last has no entry.
- `hour_of_day` — the same per local hour, 24 entries with `hour` 0 to 23,
  added up over the days of the period. Divide by the number of days for an
  average.
- `record` — `first_sample_at`, `last_sample_at`, `recording`.

### `get_timeline`

The work log. The arguments of `get_report`; at most 31 days. Answer: `since`,
`until`, `from`, `to`, `tz` and `record` as above, and

- `days` — every day of the period, with `date`, `has_work`, `work_start` and
  `work_end` (`null` without work; the end may lie on the next date),
  `active_seconds`, `operating_seconds`, `present_seconds`, `carried_in`,
  `carried_out`, and `sessions`: each with `start`, `end`, the same seconds and
  marks, and `breaks` (`start`, `end`, `seconds`). The time between two sessions
  is not a break. Today's last `end` is the last activity so far.
- `rules` — the settings the log was derived under: `break_threshold_seconds`,
  `session_gap_seconds`, `day_start_hour`, `day_boundary` (`session` or
  `strict`), `idle_before_away_seconds` (no input up to this long before the
  display goes off counts as away) and `brief_visit_seconds` (activity up to
  this long between two breaks is not counted).

For a longer log, ask month by month.

## Errors

A failed call answers `{"code", "message", "details"}`.

| `code` | When | What to do |
|---|---|---|
| `invalid_arguments` | An unknown argument, a wrong type, a value outside its set, a date that is not one, `period` together with a date, a `since` in the future, or an `until` before `since`. `details.argument` names it. | Fix it and call again. |
| `range_too_large` | The period is over the tool's limit. `details.max_days` says how many days it takes. | Ask for it in parts. |
| `no_data` | Nothing has been recorded on this machine yet. | Ask the user to start recording in the ActiveLens app or with `active-lens install`. |
| `store_unreadable` | The record cannot be opened or read, or kept changing while it was read. | Call again. If it stays, check the file's permissions and the sandbox this server runs in. |
| `config_invalid` | config.toml cannot be read, or holds a setting that is unknown or out of range. | The message names the file and the setting; the user corrects it and checks with `active-lens doctor`. |
| `internal_error` | A defect. | Report it with the message. |
