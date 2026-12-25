package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/tamcore/packtrace/internal/battery"
)

const rounds = 15

// servers opens the same database twice, like two processes.
func servers(t *testing.T) (*Store, *Store) {
	t.Helper()
	dir := t.TempDir()
	return openDB(t, dir), openDB(t, dir)
}

func together(tasks ...func()) {
	var wg sync.WaitGroup
	for _, f := range tasks {
		wg.Go(f)
	}
	wg.Wait()
}

func protect(t *testing.T, db *Store, v Vehicle, hash string) string {
	t.Helper()
	code, err := db.IssueSetupCode(t.Context(), v, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	token, err := db.Enroll(t.Context(), v, code, hash, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	return token
}

func TestServersImportARecordingOnce(t *testing.T) {
	one, two := servers(t)
	a, _ := vehicles(t)
	_, raw := nativeReport(t, openDB(t, t.TempDir()), a)
	saves := []func(string) string{importer(t, one, a, raw), importer(t, two, a, raw)}
	ids := make([]string, 8)
	tasks := make([]func(), len(ids))
	for i := range ids {
		tasks[i] = func() { ids[i] = saves[i%2]("") }
	}
	together(tasks...)
	if len(slices.Compact(ids)) != 1 || liveSources(t, one) != 1 {
		t.Fatal("saved more than once", ids)
	}
}

func TestPasswordChangeEndsSimultaneousOpenings(t *testing.T) {
	ctx := t.Context()
	one, two := servers(t)
	a, _ := vehicles(t)
	token := protect(t, one, a, "hash 0")
	for i := range rounds {
		old, next := fmt.Sprint("hash ", i), fmt.Sprint("hash ", i+1)
		opened := make([]string, 4)
		var err error
		open := func(j int) func() { return func() { opened[j], _ = two.Unlock(ctx, a, old, time.Now()) } }
		together(open(0), open(1), open(2), open(3),
			func() { token, err = one.SetPassword(ctx, token, a, time.Now(), old, next) })
		if err != nil {
			t.Fatal(err)
		}
		for _, o := range opened {
			if o == "" {
				continue
			}
			if _, err := one.Lookup(ctx, o, time.Now()); err == nil {
				t.Fatal("a session with the old password survived the change, round", i)
			}
		}
	}
}

// patiently repeats a call a few times while the database is busy, because the writers of a test can hold the lock for
// longer than the busy timeout.
func patiently(do func() error) error {
	const attempts = 5
	var err error
	for range attempts {
		if err = do(); !IsBusy(err) {
			break
		}
	}
	return err
}

func TestPatientlyHasALimit(t *testing.T) {
	busy, other := serverError{state: "SQLSTATE 55P03"}, errors.New("other")
	for _, c := range []struct {
		answers []error
		want    error
		calls   int
	}{{[]error{nil}, nil, 1}, {[]error{busy, busy, nil}, nil, 3}, {[]error{busy, other}, other, 2},
		{[]error{busy}, busy, 5}} {
		calls := 0
		err := patiently(func() error {
			calls++
			return c.answers[min(calls, len(c.answers))-1]
		})
		if !errors.Is(err, c.want) || calls != c.calls {
			t.Error(c.answers, err, calls)
		}
	}
}

// A write that a request started earlier must not land after the end of the session was confirmed.
func TestNoWriteAfterTheEndOfTheSession(t *testing.T) {
	ctx := t.Context()
	for name, end := range map[string]func(*Store, string, Vehicle) error{
		"closed": func(db *Store, token string, _ Vehicle) error { return db.Lock(ctx, token) },
		"password": func(db *Store, token string, v Vehicle) error {
			_, err := db.SetPassword(ctx, token, v, time.Now(), "old", "new")
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			one, two := servers(t)
			a, _ := vehicles(t)
			token := protect(t, one, a, "old")
			var added atomic.Int64
			var stop atomic.Bool // set on every way out, so that a failure cannot hang
			write := func() {
				defer stop.Store(true)
				for last := false; !last; added.Add(1) {
					last = stop.Load() // one more write must fail after the end
					if _, err := two.AddTest(ctx, token, a, time.Now(), workshop("2026-05-01")); err != nil {
						if !errors.Is(err, ErrDenied) {
							t.Error(err)
						}
						return
					}
				}
			}
			var atEnd int64
			together(write, write, write, func() {
				defer stop.Store(true)
				for added.Load() < 5 && !stop.Load() {
					time.Sleep(time.Millisecond)
				}
				if added.Load() < 5 {
					t.Error("the writers stopped before the end of the session")
				}
				if err := patiently(func() error { return end(one, token, a) }); err != nil {
					t.Error(err)
					return
				}
				atEnd, _ = one.RemoveTests(ctx, a, false)
			})
			if n, err := one.RemoveTests(ctx, a, false); err != nil || n != atEnd {
				t.Error("entries at the end of the session and later", atEnd, n, err)
			}
		})
	}
}

func TestOneOfSeveralChangesWins(t *testing.T) {
	ctx := t.Context()
	one, two := servers(t)
	a, _ := vehicles(t)
	id, token := enter(t, one, a, workshop("2026-05-01")), session(t, one, a)
	var won, stale atomic.Int64
	tasks := make([]func(), 8)
	for i := range tasks {
		db := []*Store{one, two}[i%2]
		tasks[i] = func() {
			err := db.UpdateTest(ctx, token, a, time.Now(), id, 1, workshop(fmt.Sprintf("2026-06-0%d", i+1)))
			switch {
			case err == nil:
				won.Add(1)
			case errors.Is(err, ErrStale):
				stale.Add(1)
			default:
				t.Error(err)
			}
		}
	}
	together(tasks...)
	if e, err := one.Test(ctx, a, id); err != nil || won.Load() != 1 || stale.Load() != 7 || e.Revision != 2 {
		t.Error(won.Load(), stale.Load(), e.Revision, err)
	}
}

func TestSetupCodeWorksOnceOnSeveralServers(t *testing.T) {
	ctx := t.Context()
	one, two := servers(t)
	a, _ := vehicles(t)
	for i := range rounds {
		code, err := one.IssueSetupCode(ctx, a, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		var won atomic.Int64
		enroll := func(db *Store) func() {
			return func() {
				if _, err := db.Enroll(ctx, a, code, "hash", time.Now()); err == nil {
					won.Add(1)
				} else if !errors.Is(err, ErrDenied) {
					t.Error(err)
				}
			}
		}
		together(enroll(one), enroll(two), enroll(one), enroll(two))
		if won.Load() != 1 {
			t.Fatal("round", i, "enrolled", won.Load())
		}
	}
}

func rowCount(t *testing.T, db *Store, table string) int {
	t.Helper()
	var n int
	if err := db.db.QueryRowContext(t.Context(), "SELECT count(*) FROM "+table).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestDeletionLeavesNoSimultaneousEntry(t *testing.T) {
	ctx := t.Context()
	one, two := servers(t)
	a, _ := vehicles(t)
	token, b := session(t, one, a), Bounds{"x", 1, 2}
	for range rounds {
		id := seed(t, one, a, time.Now())
		entry := func(write func() error) func() {
			return func() {
				if err := write(); err != nil && !errors.Is(err, sql.ErrNoRows) {
					t.Error(err)
				}
			}
		}
		together(
			entry(func() error { return two.Confirm(ctx, token, a, time.Now(), id, b) }),
			entry(func() error {
				return two.SetDashboard(ctx, token, a, time.Now(), id, b, battery.Dashboard{Start: 90, End: 10})
			}),
			entry(func() error { return two.CorrectCapture(ctx, token, a, time.Now(), id, correctedDay) }),
			func() {
				if _, err := one.Remove(ctx, a, id, ScopeReport, true); err != nil {
					t.Error(err)
				}
			})
	}
	for _, table := range append([]string{reportTable}, entryTables...) {
		if n := rowCount(t, one, table); n != 0 {
			t.Error(table, "still has rows", n)
		}
	}
}

func TestSimultaneousDeletionsForgetTheProfile(t *testing.T) {
	ctx := t.Context()
	one, two := servers(t)
	a, _ := vehicles(t)
	token := session(t, one, a)
	for i := range rounds {
		first, second := seed(t, one, a, time.Now()), seed(t, one, a, time.Now())
		if err := one.Remember(ctx, token, a, time.Now(), assumed(t).Variant); err != nil {
			t.Fatal(err)
		}
		drop := func(db *Store, id string) func() {
			return func() {
				if _, err := db.Remove(ctx, a, id, ScopeReport, true); err != nil {
					t.Error(err)
				}
			}
		}
		together(drop(one, first), drop(two, second))
		if ref, err := one.Preference(ctx, a); err != nil || ref != nil {
			t.Fatal("the last deletion kept the profile, round", i, err)
		}
	}
}

func TestSimultaneousRetentionCountsOnce(t *testing.T) {
	ctx := t.Context()
	one, two := servers(t)
	a, b := vehicles(t)
	for i := range rounds {
		for _, v := range []Vehicle{a, b, a} {
			seed(t, one, v, time.Now().Add(-time.Hour))
		}
		var total atomic.Int64
		expire := func(db *Store) func() {
			return func() {
				n, _, err := db.Expire(ctx, time.Now(), true)
				if err != nil {
					t.Error(err)
				}
				total.Add(int64(n))
			}
		}
		together(expire(one), expire(two))
		if total.Load() != 3 {
			t.Fatal("round", i, "counted", total.Load())
		}
	}
}

func TestSimultaneousCheckpointsAreNoReader(t *testing.T) {
	sqliteOnly(t)
	one, two := servers(t)
	a, _ := vehicles(t)
	flush := func(db *Store) func() {
		return func() {
			if err := db.flush(t.Context(), db.db.pool, busyTimeout); err != nil {
				t.Error(err)
			}
		}
	}
	for range 10 * rounds {
		seed(t, one, a, time.Now())
		together(flush(one), flush(two))
	}
}

// One slow request must not block the other vehicles on PostgreSQL. SQLite has a single writer.
func TestVehiclesDoNotBlockEachOther(t *testing.T) {
	dir := t.TempDir()
	postgresOnly(t, dir)
	db := openDB(t, dir)
	a, b := vehicles(t)
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	err := db.exclusive(ctx, a.Key, func(*sql.Tx) error {
		if _, err := db.Unlock(ctx, b, "", time.Now()); err != nil {
			return err
		}
		start := time.Now()
		_, err := db.Unlock(ctx, a, "", time.Now())
		if err == nil || !strings.Contains(err.Error(), "holds the lock") || time.Since(start) < 4*time.Second {
			t.Error("a second write for the vehicle must wait, but not forever", time.Since(start), err)
		}
		return nil
	})
	if err != nil {
		t.Error(err)
	}
}
