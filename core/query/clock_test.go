package query

import "time"

// clockNow is the now the tests read at. The read is held to it and the
// fixtures are dated in 2026, so it lies far after them. Tests that need a
// particular now set it and restore this one.
var clockNow = func() time.Time { return time.Date(2100, 1, 1, 0, 0, 0, 0, time.UTC) }
