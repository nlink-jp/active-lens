package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/nlink-jp/active-lens/core/activity"
)

// What View answers when there is nothing to read from.
var (
	ErrNoStore    = errors.New("no record")            // there is no file, or no record in it yet
	ErrUnreadable = errors.New("record is unreadable") // it cannot be opened or read, or keeps changing
)

// Reader is the record as View opens it: read-only, every answer from the same
// moment. The methods are Store's.
type Reader interface {
	Query(since, until time.Time) ([]activity.Sample, error)
	LastBefore(t time.Time) (sample activity.Sample, ok bool, err error)
	FirstAfter(t time.Time) (sample activity.Sample, ok bool, err error)
	Last() (sample activity.Sample, ok bool, err error)
}

// viewAttempts bounds the rereads of a record that changes under View.
const viewAttempts = 3

// View calls fn with the record at path, opened to read and nothing else: the
// record is not changed, and it may lie where this process cannot write. fn sees one moment of it. It may be called again when the record
// changed while it was read without a lock; what an earlier call produced must
// then be dropped.
func View(ctx context.Context, path string, fn func(Reader) error) error {
	// SQLite looks for the -wal beside the file a link leads to. Looking beside
	// the link instead would miss it, and the latest samples with it.
	real, err := filepath.EvalSymlinks(path)
	if errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("%w at %s", ErrNoStore, path)
	}
	if err != nil {
		return fmt.Errorf("%w: %v", ErrUnreadable, err)
	}
	path = real
	var last error
	for range viewAttempts {
		before, err := stateOf(path)
		if errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("%w at %s", ErrNoStore, path)
		}
		if err != nil {
			return fmt.Errorf("%w: %v", ErrUnreadable, err)
		}
		err = viewOnce(ctx, path, before, fn)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if before.wal && !errors.Is(err, ErrUnreadable) {
			return err // read under SQLite's own locks: whatever it says holds
		}
		if after, serr := stateOf(path); serr == nil && before.same(after) {
			return err
		}
		last = err
	}
	if last != nil {
		return fmt.Errorf("%w: it kept changing while it was read (%v)", ErrUnreadable, last)
	}
	return fmt.Errorf("%w: it kept changing while it was read", ErrUnreadable)
}

// fileState is what tells two moments of a database file apart.
type fileState struct {
	info os.FileInfo
	wal  bool
}

func stateOf(path string) (fileState, error) {
	fi, err := os.Stat(path)
	if err != nil {
		return fileState{}, err
	}
	_, werr := os.Stat(path + "-wal")
	return fileState{info: fi, wal: werr == nil}, nil
}

func (a fileState) same(b fileState) bool {
	return a.wal == b.wal && a.info.Size() == b.info.Size() &&
		a.info.ModTime().Equal(b.info.ModTime()) && os.SameFile(a.info, b.info)
}

func viewOnce(ctx context.Context, path string, st fileState, fn func(Reader) error) error {
	db, err := sql.Open("sqlite", readOnlyURI(path, st.wal))
	if err != nil {
		return unreadable(err)
	}
	defer db.Close()
	tx, err := db.BeginTx(ctx, nil) // one transaction: every query sees the same moment
	if err != nil {
		return unreadable(err)
	}
	defer tx.Rollback()
	// The daemon creates the file before the table. A file that holds other
	// tables is somebody else's, and the queries say so.
	var tables int
	if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM sqlite_master`).Scan(&tables); err != nil {
		return unreadable(err)
	}
	if tables == 0 {
		return fmt.Errorf("%w at %s", ErrNoStore, path)
	}
	return fn(&view{reads{tx}})
}

func unreadable(err error) error {
	if err == nil {
		return nil
	}
	return fmt.Errorf("%w: %v", ErrUnreadable, err)
}

// view reads inside View's transaction. Every failure is ErrUnreadable.
type view struct{ r reads }

func (v *view) Query(since, until time.Time) ([]activity.Sample, error) {
	out, err := v.r.Query(since, until)
	return out, unreadable(err)
}

func (v *view) LastBefore(t time.Time) (activity.Sample, bool, error) {
	s, ok, err := v.r.LastBefore(t)
	return s, ok, unreadable(err)
}

func (v *view) FirstAfter(t time.Time) (activity.Sample, bool, error) {
	s, ok, err := v.r.FirstAfter(t)
	return s, ok, unreadable(err)
}

func (v *view) Last() (activity.Sample, bool, error) {
	s, ok, err := v.r.Last()
	return s, ok, unreadable(err)
}
