package store

import (
	"bytes"
	"errors"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

const mib = 1 << 20

func measure(t *testing.T, f func(string) (int64, error)) {
	t.Helper()
	before := FreeSpace
	t.Cleanup(func() { FreeSpace = before })
	FreeSpace = f
}

// volume simulates a file system of size bytes that has only the files in dir.
func volume(t *testing.T, dir string, size int64) (free func() int64) {
	t.Helper()
	free = func() int64 {
		left := size
		files, err := filepath.Glob(filepath.Join(dir, databaseFile+"*"))
		if err != nil {
			t.Error(err)
		}
		for _, name := range files {
			if info, err := os.Stat(name); err == nil {
				left -= info.Size()
			}
		}
		return left
	}
	measure(t, func(string) (int64, error) { return free(), nil })
	return free
}

func inputs(t *testing.T, sizes ...int) []Upload {
	t.Helper()
	r, _ := snapshot(t)
	out := make([]Upload, len(sizes))
	for i, n := range sizes {
		out[i] = Upload{Report: r, Profile: assumed(t), Raw: []string{strings.Repeat("a", n)}}
	}
	return out
}

// fullVolume returns a store whose volume refuses the next import of 2 MiB, and its reports.
func fullVolume(t *testing.T) (db *Store, token string, free func() int64, ids []string) {
	t.Helper()
	sqliteOnly(t)
	dir := t.TempDir()
	db = openDB(t, dir)
	free = volume(t, dir, reserve+20*mib)
	a, _ := cars(t, db)
	token = session(t, db, a)
	for {
		saved, err := db.Import(t.Context(), token, a, time.Now(), inputs(t, 2*mib))
		if errors.Is(err, ErrNoSpace) {
			return db, token, free, ids
		}
		if err != nil || len(ids) > 20 {
			t.Fatal(len(ids), err)
		}
		ids = append(ids, saved[0].ID)
	}
}

func TestImportsKeepTheReserve(t *testing.T) {
	db, token, free, ids := fullVolume(t)
	if len(ids) < 8 {
		t.Error("refused with much space left, after", len(ids))
	}
	if left := free(); left < reserve {
		t.Errorf("only %d MiB are left", left/mib)
	}
	a, b := cars(t, db)
	before := content(t, db)
	for name, uploads := range map[string][]Upload{"single": inputs(t, 2*mib), "batch": inputs(t, 1, 1, 2*mib)} {
		if got, err := db.Import(t.Context(), token, a, time.Now(), uploads); !errors.Is(err, ErrNoSpace) || got != nil {
			t.Error(name, got, err)
		}
	}
	if !slices.Equal(content(t, db), before) {
		t.Error("a refused import stored something")
	}
	session(t, db, b)
	if err := db.Ready(t.Context()); err != nil {
		t.Error(err)
	}
}

func TestImportsUseFreedPages(t *testing.T) {
	db, token, _, ids := fullVolume(t)
	a, _ := cars(t, db)
	for _, id := range ids[:4] {
		if _, err := db.Remove(t.Context(), a, id, ScopeReport, true); err != nil {
			t.Fatal(err)
		}
	}
	for i := range 3 {
		if _, err := db.Import(t.Context(), token, a, time.Now(), inputs(t, 2*mib)); err != nil {
			t.Error(i, "the pages of removed reports do not count:", err)
		}
	}
}

type attempt struct {
	uploads []Upload
	saved   []Saved
	err     error
}

// attempts imports n different batches of 2 MiB at the same time. The servers share them.
func attempts(t *testing.T, n int, a Vehicle, servers ...*Store) []attempt {
	t.Helper()
	tokens := make([]string, len(servers))
	for i, db := range servers {
		tokens[i] = session(t, db, a)
	}
	out, tasks := make([]attempt, n), make([]func(), n)
	for i := range out {
		at, db, token := &out[i], servers[i%len(servers)], tokens[i%len(servers)]
		at.uploads = inputs(t, mib, mib)
		for j := range at.uploads {
			at.uploads[j].Raw[0] = strings.Repeat(string(rune('A'+2*i+j)), mib)
		}
		tasks[i] = func() { at.saved, at.err = db.Import(t.Context(), token, a, time.Now(), at.uploads) }
	}
	together(tasks...)
	return out
}

// allOrNothing counts the saved batches. Every other batch must be refused and must leave nothing.
func allOrNothing(t *testing.T, db *Store, a Vehicle, all []attempt) int {
	t.Helper()
	n := 0
	for i, at := range all {
		if errors.Is(at.err, ErrNoSpace) && at.saved == nil {
			continue
		}
		if at.err != nil || len(at.saved) != len(at.uploads) {
			t.Fatal(i, at.saved, at.err)
		}
		n++
		for j, s := range at.saved {
			if _, raw, err := db.Get(t.Context(), a, s.ID, true); err != nil || !slices.Equal(raw, at.uploads[j].Raw) {
				t.Error(i, j, "wrong original", err)
			}
		}
	}
	var reports, summaries int
	const count = "SELECT (SELECT count(*) FROM reports),(SELECT count(*) FROM summaries)"
	if err := db.db.QueryRowContext(t.Context(), count).Scan(&reports, &summaries); err != nil {
		t.Fatal(err)
	}
	if reports != 2*n || summaries != 2*n {
		t.Errorf("%d reports and %d summaries of %d batches", reports, summaries, n)
	}
	return n
}

// The database file never gets smaller, so its size at the end shows the largest use.
func TestSimultaneousImportsKeepTheReserve(t *testing.T) {
	const batches = 24
	for name, servers := range map[string]int{"one server": 1, "two servers": 2} {
		t.Run(name, func(t *testing.T) {
			sqliteOnly(t)
			dir := t.TempDir()
			free := volume(t, dir, reserve+11*mib)
			all := make([]*Store, servers)
			for i := range all {
				all[i] = openDB(t, dir)
			}
			a, _ := cars(t, all[0])
			n := allOrNothing(t, all[0], a, attempts(t, batches, a, all...))
			if n == 0 || n == batches {
				t.Error("want some batches", n)
			}
			if err := all[0].checkpoint(t.Context()); err != nil {
				t.Fatal(err)
			}
			left := free() - reserve
			if left < 0 {
				t.Errorf("used %d KiB of the reserve", -left>>10)
			}
			t.Logf("saved %d of %d batches, %d KiB above the reserve", n, batches, left>>10)
		})
	}
}

// The log keeps the size of the largest write, so a large import must not block the next one.
func TestLogOfAnImportIsNoUsedSpace(t *testing.T) {
	sqliteOnly(t)
	dir := t.TempDir()
	db := openDB(t, dir)
	a, _ := cars(t, db)
	token := session(t, db, a)
	volume(t, dir, reserve+40*mib)
	for i := range 2 {
		if _, err := db.Import(t.Context(), token, a, time.Now(), inputs(t, 16*mib)); err != nil {
			t.Error(i, err)
		}
	}
}

// While a reader is active, imports stay in the log and need the same space again in the database file.
func TestImportsLeaveSpaceForTheLogOfAReader(t *testing.T) {
	sqliteOnly(t)
	dir := t.TempDir()
	db := openDB(t, dir)
	a, _ := cars(t, db)
	token := session(t, db, a)
	free := volume(t, dir, 200*mib)
	reader, _ := longReader(t, filepath.Join(dir, databaseFile+"-wal"))
	save := func() ([]Saved, error) { return db.Import(t.Context(), token, a, time.Now(), inputs(t, 16*mib)) }
	var last []Saved
	n := 0
	for ; ; n++ {
		saved, err := save()
		if errors.Is(err, ErrNoSpace) {
			break
		}
		if err != nil || n > 20 {
			t.Fatal(n, err)
		}
		last = saved
	}
	if n < 3 {
		t.Fatal("refused with much space left, after", n)
	}
	if err := reader.Rollback(); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, databaseFile)
	left := free()
	before, err := fileSize(file)
	if err != nil {
		t.Fatal(err)
	}
	if err = db.flush(t.Context(), db.db.pool, busyTimeout); err != nil {
		t.Fatal(err)
	}
	after, err := fileSize(file)
	if err != nil || after-before > left {
		t.Fatalf("the checkpoint needed %d MiB of %d MiB: %v", (after-before)/mib, left/mib, err)
	}
	if left = free(); left < reserve {
		t.Errorf("only %d MiB are left", left/mib)
	}
	if _, err = db.Remove(t.Context(), a, last[0].ID, ScopeReport, true); err != nil {
		t.Error("deletion", err)
	}
	if _, err = save(); err != nil {
		t.Error("import after the end of the reader", err)
	}
}

func TestSpaceHoldsAnImport(t *testing.T) {
	const largest = 34 * mib
	for name, c := range map[string]struct {
		space
		size int64
		want bool
	}{
		"new volume of the chart":             {space{file: 900 * mib}, largest, true},
		"new volume of 128 MiB":               {space{file: 120 * mib}, largest, true},
		"exactly the reserve":                 {space{file: reserve + mib}, mib, true},
		"one byte of the reserve":             {space{file: reserve + mib}, mib + 1, false},
		"free pages at the reserve":           {space{file: reserve, pages: 200 * mib}, largest, true},
		"free pages, but no room for the log": {space{file: 20 * mib, pages: 200 * mib}, largest, false},
		"no limit":                            {unlimited, largest, true},
	} {
		if got := c.holds(c.size); got != c.want {
			t.Error(name, got)
		}
	}
}

func TestUnreadableSpaceBlocksNoImport(t *testing.T) {
	sqliteOnly(t)
	db := openDB(t, t.TempDir())
	a, _ := cars(t, db)
	token := session(t, db, a)
	measure(t, func(string) (int64, error) { return 0, fs.ErrPermission })
	var log bytes.Buffer
	before := slog.Default()
	t.Cleanup(func() { slog.SetDefault(before) })
	slog.SetDefault(slog.New(slog.NewTextHandler(&log, nil)))
	for range 2 {
		if _, err := db.Import(t.Context(), token, a, time.Now(), inputs(t, 1)); err != nil {
			t.Fatal(err)
		}
	}
	if n := strings.Count(log.String(), "level=WARN"); n != 1 {
		t.Errorf("%d warnings: %s", n, &log)
	}
}

func TestFreeSpace(t *testing.T) {
	dir := t.TempDir()
	if n, err := FreeSpace(dir); err != nil || n <= 0 {
		t.Error(n, err)
	}
	if n, err := FreeSpace(filepath.Join(dir, "missing")); err == nil {
		t.Error("measured a missing file", n)
	}
}

func TestKnownRecordingNeedsNoSpace(t *testing.T) {
	sqliteOnly(t)
	dir := t.TempDir()
	db := openDB(t, dir)
	a, _ := cars(t, db)
	token, uploads := session(t, db, a), trips(t, 1)
	first, err := db.Import(t.Context(), token, a, time.Now(), uploads)
	if err != nil {
		t.Fatal(err)
	}
	volume(t, dir, 0)
	again, err := db.Import(t.Context(), token, a, time.Now(), uploads)
	if err != nil || !again[0].Known || again[0].ID != first[0].ID {
		t.Error(again, err)
	}
}
