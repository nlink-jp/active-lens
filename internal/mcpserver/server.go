// Package mcpserver answers questions about the activity record as Model
// Context Protocol tools over stdio (ADR-0006). The protocol is nlink-jp/mcp's
// and the tool conventions are nlink-jp/mcptool's (organization ADR-030,
// ADR-031); the figures are core/query's, the ones the CLI prints. This package
// holds what is left: reading the arguments, the shape of the answers, the
// error codes.
//
// It only reads. The config file and the record are opened for each call and
// closed after it, the record read-only. No activity signal is sampled and
// nothing is sent anywhere.
package mcpserver

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/nlink-jp/mcptool"

	"github.com/nlink-jp/active-lens/core/activity"
	"github.com/nlink-jp/active-lens/core/config"
	"github.com/nlink-jp/active-lens/core/query"
	"github.com/nlink-jp/active-lens/core/store"
)

type service struct {
	configPath, dataDir string
	now                 func() time.Time // its location is the one days are counted in
}

// New returns the server reading the config at configPath and the record it
// points to, dataDir's by default. Serve it with mcptool/serve's Run. Neither
// need exist yet.
func New(configPath, dataDir, version string) (*mcptool.Server, error) {
	return newServer(&service{configPath: configPath, dataDir: dataDir, now: time.Now}, version)
}

func newServer(s *service, version string) (*mcptool.Server, error) {
	ms, err := mcptool.New(mcptool.Info{Name: "active-lens", Version: version, Instructions: instructions}, mcptool.Options{})
	if err != nil {
		return nil, err
	}
	for _, add := range []func(*mcptool.Server) error{s.addUsage, s.addNow, s.addReport, s.addTimeline} {
		if err := add(ms); err != nil {
			return nil, err
		}
	}
	return ms, nil
}

// config reads the settings. On every call, so that a change counts at once.
func (s *service) config() (config.Config, error) {
	cfg, err := config.Load(s.configPath, s.dataDir)
	if err != nil {
		return cfg, mcptool.Errorf(CodeConfigInvalid, "%s: %v", s.configPath, err)
	}
	return cfg, nil
}

// view reads the record once for an answer. fn may run more than once
// (store.View), so it assigns and never accumulates.
func view(ctx context.Context, cfg config.Config, fn func(store.Reader) error) error {
	return storeError(store.View(ctx, cfg.DBPath, fn))
}

// extent is how far the record reaches.
type extent struct {
	first, last activity.Sample
	recording   bool // last is fresh enough for the daemon to be at work
}

// extentOf finds the first sample and the last one not stamped after now: the
// clock may have been set back, and a sample ahead of it describes nothing yet.
func extentOf(r store.Reader, cfg config.Config, now time.Time) (extent, error) {
	var e extent
	var ok bool
	var err error
	if e.last, ok, err = r.LastBefore(now.Add(time.Second)); err != nil {
		return e, err
	}
	if !ok {
		return e, errNoData
	}
	if e.first, _, err = r.FirstAfter(time.Unix(-1<<40, 0)); err != nil {
		return e, err
	}
	e.recording = now.Sub(e.last.TS) <= query.StaleAfter(cfg)
	return e, nil
}

// stopped says that samples no longer arrive and since when. Why is not known
// here: the daemon may be gone, or the Mac has only just woken.
func (e extent) stopped(now time.Time) string {
	return fmt.Sprintf("No sample has been recorded for %s: recording has stopped, or the Mac has just woken. What happened since is not known. "+
		"The user checks with `active-lens status`.", roughly(now.Sub(e.last.TS)))
}

// roughly renders an age in its largest unit.
func roughly(d time.Duration) string {
	switch {
	case d >= 48*time.Hour:
		return fmt.Sprintf("%d days", int(d/(24*time.Hour)))
	case d >= 2*time.Hour:
		return fmt.Sprintf("%d hours", int(d/time.Hour))
	default:
		return fmt.Sprintf("%d minutes", int(d/time.Minute))
	}
}

// cappedNote is core/query's note as a sentence of its own.
func cappedNote() string {
	return strings.ToUpper(query.CappedNote[:1]) + query.CappedNote[1:] + "."
}

// stamp renders an instant as RFC 3339 in loc.
func stamp(t time.Time, loc *time.Location) string { return t.In(loc).Format(time.RFC3339) }

func stampUnix(sec int64, loc *time.Location) string { return stamp(time.Unix(sec, 0), loc) }
