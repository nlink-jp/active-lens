package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/nlink-jp/active-lens/core/activity"
)

func rec(ts int64) activity.Sample {
	return activity.Sample{TS: time.Unix(ts, 0), State: activity.Operating}
}

func addSamples(t *testing.T, path string, ss ...activity.Sample) {
	t.Helper()
	st, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	for _, s := range ss {
		if err := st.Append(s); err != nil {
			t.Fatal(err)
		}
	}
}

func countIn(n *int) func(Reader) error {
	return func(r Reader) error {
		recs, err := r.Query(time.Time{}, time.Time{})
		*n = len(recs)
		return err
	}
}

func names(t *testing.T, dir string) string {
	t.Helper()
	es, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range es {
		out = append(out, e.Name())
	}
	return fmt.Sprint(out)
}

// Reading leaves the file's bytes and its directory as they were, and works
// where nothing can be written.
func TestView_WritesNothing(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "activity.db")
	addSamples(t, path, rec(100), rec(200))
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	files := names(t, dir)
	if err := os.Chmod(path, 0o400); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })

	n := 0
	if err := View(context.Background(), path, countIn(&n)); err != nil || n != 2 {
		t.Fatalf("read %d records, %v; want 2", n, err)
	}
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(before) != string(after) {
		t.Error("the store's bytes changed")
	}
	if got := names(t, dir); got != files {
		t.Errorf("directory was %s, is %s", files, got)
	}
}

// What a running writer has committed but not checkpointed lives in the -wal.
func TestView_SeesWhatIsStillInTheWAL(t *testing.T) {
	path := filepath.Join(t.TempDir(), "activity.db")
	st, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := st.Append(rec(100)); err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Stat(path + "-wal"); err != nil || fi.Size() == 0 {
		t.Fatalf("the test needs a filled -wal: %v, %v", fi, err)
	}
	n := 0
	if err := View(context.Background(), path, countIn(&n)); err != nil || n != 1 {
		t.Errorf("read %d records, %v; want the one in the WAL", n, err)
	}
}

// A store that a writer changed while it was read without a lock is read again;
// one that never holds still is an error, not an answer.
func TestView_RereadsAStoreThatChanged(t *testing.T) {
	path := filepath.Join(t.TempDir(), "activity.db")
	addSamples(t, path, rec(100))

	calls, n := 0, 0
	err := View(context.Background(), path, func(r Reader) error {
		calls++
		if err := countIn(&n)(r); err != nil {
			return err
		}
		if calls == 1 {
			addSamples(t, path, rec(200))
		}
		return nil
	})
	if err != nil || calls != 2 || n != 2 {
		t.Errorf("calls=%d records=%d err=%v; want 2 calls and the new record", calls, n, err)
	}

	calls = 0
	err = View(context.Background(), path, func(r Reader) error {
		calls++
		addSamples(t, path, rec(int64(300+calls)))
		return nil
	})
	if !errors.Is(err, ErrUnreadable) || calls != viewAttempts {
		t.Errorf("calls=%d err=%v; want ErrUnreadable after %d", calls, err, viewAttempts)
	}
}

// Every query of one View answers from the same moment, even with a writer
// committing between them.
func TestView_OneMomentAcrossQueries(t *testing.T) {
	path := filepath.Join(t.TempDir(), "activity.db")
	st, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := st.Append(rec(100)); err != nil {
		t.Fatal(err)
	}
	first, second := 0, 0
	err = View(context.Background(), path, func(r Reader) error {
		if err := countIn(&first)(r); err != nil {
			return err
		}
		if err := st.Append(rec(200)); err != nil {
			return err
		}
		return countIn(&second)(r)
	})
	if err != nil || first != 1 || second != 1 {
		t.Errorf("first=%d second=%d err=%v; want the same moment twice", first, second, err)
	}
}

func TestView_WhatItCannotRead(t *testing.T) {
	ctx := context.Background()
	ok := func(Reader) error { return nil }

	dir := t.TempDir()
	absent := filepath.Join(dir, "sub", "activity.db")
	if err := View(ctx, absent, ok); !errors.Is(err, ErrNoStore) {
		t.Errorf("absent: %v, want ErrNoStore", err)
	}
	if got := names(t, dir); got != "[]" {
		t.Errorf("an absent store was created: %s", got)
	}

	text := filepath.Join(dir, "text.db")
	if err := os.WriteFile(text, []byte("this is not a database, it is a line of text\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	// A database that is not a record: no table to read.
	foreign := filepath.Join(dir, "foreign.db")
	db, err := sql.Open("sqlite", fileURI(foreign))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("CREATE TABLE other (x)"); err != nil {
		t.Fatal(err)
	}
	db.Close()
	reads := map[string]func(Reader) error{
		"Query":      func(r Reader) error { _, err := r.Query(time.Time{}, time.Time{}); return err },
		"LastBefore": func(r Reader) error { _, _, err := r.LastBefore(time.Now()); return err },
		"FirstAfter": func(r Reader) error { _, _, err := r.FirstAfter(time.Now()); return err },
		"Last":       func(r Reader) error { _, _, err := r.Last(); return err },
	}
	for name, read := range reads {
		for _, path := range []string{text, foreign} {
			if err := View(ctx, path, read); !errors.Is(err, ErrUnreadable) {
				t.Errorf("%s of %s: %v, want ErrUnreadable", name, filepath.Base(path), err)
			}
		}
	}

	// What fn itself objects to is passed on as it is.
	mine := errors.New("mine")
	if err := View(ctx, foreign, func(Reader) error { return mine }); err != mine {
		t.Errorf("fn's own error came back as %v", err)
	}
}

// SQLite keeps the -wal beside the file a link leads to, not beside the link.
func TestView_ThroughASymlinkSeesTheWAL(t *testing.T) {
	path, link := filepath.Join(t.TempDir(), "activity.db"), filepath.Join(t.TempDir(), "link.db")
	addSamples(t, path, rec(100))
	if err := os.Symlink(path, link); err != nil {
		t.Fatal(err)
	}
	w, err := Open(link)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	if err := w.Append(rec(200)); err != nil {
		t.Fatal(err)
	}
	n := 0
	if err := View(context.Background(), link, countIn(&n)); err != nil || n != 2 {
		t.Fatalf("read %d records, %v; want 2, the last still in the -wal", n, err)
	}
}

// A file the daemon has only just created holds no record yet. It is not a
// broken one.
func TestView_AFileWithoutTheTableIsNoStore(t *testing.T) {
	path := filepath.Join(t.TempDir(), "activity.db")
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	n := 0
	if err := View(context.Background(), path, countIn(&n)); !errors.Is(err, ErrNoStore) {
		t.Errorf("got %v, want ErrNoStore", err)
	}
}
