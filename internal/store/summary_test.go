package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/tamcore/packtrace/internal/battery"
)

func analyzed(t *testing.T, files ...string) (battery.Report, []string) {
	t.Helper()
	raw := make([]string, len(files))
	for i, f := range files {
		b, err := os.ReadFile("../../testdata/" + f)
		if err != nil {
			t.Fatal(err)
		}
		raw[i] = string(b)
	}
	r, err := battery.Shipped.Analyze(raw, assumed(t))
	if err != nil {
		t.Fatal(files, err)
	}
	return r, raw
}

// varied saves reports of every kind: with and without a shown interval, renamed, corrected, imported twice and
// without inputs.
func varied(t *testing.T, db *Store, v Vehicle) []string {
	t.Helper()
	fixtures := [][]string{{"snapshot.txt"}, {"start.txt", "end.txt"}, {"drive.csv"}, {"drive.csv"}, {"midtrip.csv"},
		{"duplicates.csv"}, {"conflict.csv"}, {"reset.csv"}}
	ids := make([]string, len(fixtures))
	for i, files := range fixtures {
		r, raw := analyzed(t, files...)
		id, err := db.Save(t.Context(), v, time.Unix(int64(1_700_000_000+i), 0), r, assumed(t), raw, "")
		if err != nil {
			t.Fatal(err)
		}
		ids[i] = id
	}
	correct(t, db, v, ids[1], correctedDay)
	if err := db.Rename(t.Context(), session(t, db, v), v, time.Now(), ids[2], tripName); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Remove(t.Context(), v, ids[3], ScopeSources, true); err != nil {
		t.Fatal(err)
	}
	slices.Reverse(ids)
	return ids
}

// likeTheResults compares the histories of v with the complete results.
func likeTheResults(t *testing.T, db *Store, v Vehicle, ids []string) {
	t.Helper()
	list, err := db.List(t.Context(), v)
	if err != nil || len(list) != len(ids) {
		t.Fatal(len(list), err)
	}
	recent := past(t, db, v, len(ids), len(ids))
	for i, id := range ids {
		want, _, err := db.Get(t.Context(), v, id, false)
		if err != nil {
			t.Fatal(err)
		}
		if got := list[i]; !reflect.DeepEqual(got.Headline(), want.Headline()) || got.When() != want.When() {
			t.Errorf("%s: %v %s, want %v %s", want.Kind, got.Headline(), got.When(), want.Headline(), want.When())
		}
		want.Report = want.Reduced()
		if !reflect.DeepEqual(recent[i].Entry, want) {
			t.Errorf("past\n%+v\nwant\n%+v", recent[i].Entry, want)
		}
		if want.Intervals = nil; !reflect.DeepEqual(list[i], want) {
			t.Errorf("list\n%+v\nwant\n%+v", list[i], want)
		}
	}
}

func TestHistoriesEqualTheResults(t *testing.T) {
	db := openDB(t, t.TempDir())
	a, b := cars(t, db)
	ids := varied(t, db, a)
	other := seed(t, db, b, time.Now())
	likeTheResults(t, db, a, ids)
	likeTheResults(t, db, b, []string{other})
}

// asBefore turns the database back to schema 11.
func asBefore(t *testing.T, db *Store) {
	t.Helper()
	version := fmt.Sprintf("UPDATE schema_version SET version=%d", summarySchema-1)
	if onLite(db.db.pool) {
		version = fmt.Sprintf("PRAGMA user_version=%d", summarySchema-1)
	}
	for _, q := range []string{"DROP TABLE account_passkeys", "DROP INDEX account_handle",
		"ALTER TABLE accounts DROP COLUMN handle", "DROP TABLE summaries", "DROP INDEX vehicle_history",
		"CREATE INDEX vehicle_history ON reports(vehicle, created DESC)", "CREATE TABLE sessions(x TEXT)",
		"CREATE TABLE credentials(x TEXT)", "CREATE TABLE setup_codes(x TEXT)", version} {
		put(t, db.db.pool, q)
	}
}

func TestUpgradeSummarizesOldReports(t *testing.T) {
	dir := t.TempDir()
	db := openDB(t, dir)
	a, b := cars(t, db)
	ids, other := varied(t, db, a), seed(t, db, b, time.Now())
	o := accountWithReport(t, db.db.pool, "first", a)
	reports := dump(t, db.db.pool, reportTable)
	asBefore(t, db)
	upgraded := openDB(t, dir)
	likeTheResults(t, upgraded, a, ids)
	likeTheResults(t, upgraded, b, []string{other})
	likeTheResults(t, upgraded, Vehicle{Key: o.vehicle, Owner: o.account, Suffix: a.Suffix}, []string{o.report})
	if !slices.Equal(dump(t, upgraded.db.pool, reportTable), reports) {
		t.Error("the upgrade changed a report")
	}
}

func TestUpgradeWithAMalformedResultChangesNothing(t *testing.T) {
	dir := t.TempDir()
	db := openDB(t, dir)
	a, _ := vehicles(t)
	seed(t, db, a, time.Now())
	broken := seed(t, db, a, time.Now())
	put(t, db.db.pool, "UPDATE reports SET result=? WHERE id=?", []byte("{"), broken)
	asBefore(t, db)
	before := state(t, db.db.pool)
	if _, err := openBackend(t, dir); err == nil || !strings.Contains(err.Error(), broken) {
		t.Error("the error does not name the report", err)
	}
	wantState(t, db.db.pool, before)
}

func TestReportWithoutASummaryIsAnError(t *testing.T) {
	db := openDB(t, t.TempDir())
	a, _ := vehicles(t)
	seed(t, db, a, time.Now())
	put(t, db.db.pool, "DELETE FROM summaries")
	if list, err := db.List(t.Context(), a); err == nil {
		t.Error("the history hides a report", list)
	}
	if ps, _, err := db.Past(t.Context(), a, 9); err == nil {
		t.Error("the trend hides a report", ps)
	}
}

// summarizeAgain replaces the summaries after a test changed a result.
func summarizeAgain(t *testing.T, db *Store) {
	t.Helper()
	err := db.exclusive(t.Context(), everything, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(t.Context(), "DELETE FROM summaries")
		return errors.Join(err, addSummaries(t.Context(), tx, summarySchema))
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestSizesAreReadOnlyForTheShownReports(t *testing.T) {
	db := openDB(t, t.TempDir())
	a, b := vehicles(t)
	repeated(t, db, a, 5)
	foreign := seed(t, db, b, time.Now())
	if alone := past(t, db, a, 1, 5)[0]; alone.File != "" || alone.first == 0 {
		t.Error("compared with a report that is not shown", alone.File, alone.first)
	}
	shown := past(t, db, a, 2, 5)
	if shown[0].File == "" || shown[0].File != shown[1].File {
		t.Error("missed the equal files of two shown reports", shown[0].File, shown[1].File)
	}
	read := 0
	err := db.each(t.Context(), sizesOf(3), a, func(scanner) error {
		read++
		return nil
	}, shown[0].ID, shown[1].ID, foreign)
	if err != nil || read != 2 {
		t.Error("read the sizes of", read, "reports", err)
	}
	if !onLite(db.db.pool) {
		return
	}
	plan := planOf(t, db, sizesOf(2), rowsOf(a, shown[0].ID, shown[1].ID)...)
	if !strings.Contains(plan[0], "id=?)") {
		t.Error("visits other reports", plan)
	}
}

const (
	largeReports, largeIntervals = 30, 500
	// A history may allocate this for each report and for each of its intervals.
	perReport, perInterval = 64 << 10, 3 << 10
)

// large saves recordings with many intervals and returns the time to load all of their complete results.
func large(t *testing.T, db *Store, v Vehicle) time.Duration {
	t.Helper()
	r, raw := analyzed(t, "midtrip.csv")
	found := r.Intervals
	r.Intervals = make([]battery.Interval, largeIntervals)
	for i := range r.Intervals {
		r.Intervals[i] = found[i%len(found)]
		r.Intervals[i].From, r.Intervals[i].To = float64(100*i), float64(100*i+90)
	}
	id, err := db.Save(t.Context(), v, time.Unix(1, 0), r, assumed(t), raw, "")
	if err != nil {
		t.Fatal(err)
	}
	for i := range largeReports - 1 {
		next := newReportID()
		put(t, db.db.pool, `INSERT INTO reports SELECT ?,owner,vehicle,created+?,result,engine,first_export,second_export,
name,inputs_expired,profile FROM reports WHERE id=?`, next, i+1, id)
		put(t, db.db.pool, `INSERT INTO summaries SELECT ?,engine,profile,data,intervals FROM summaries
WHERE report=?`, next, id)
	}
	start := time.Now()
	for range largeReports {
		if _, _, err = db.Get(t.Context(), v, id, false); err != nil {
			t.Fatal(err)
		}
	}
	return time.Since(start)
}

func TestLargeHistoryIsBounded(t *testing.T) {
	db := openDB(t, t.TempDir())
	a, b := vehicles(t)
	full := large(t, db, a)
	seed(t, db, b, time.Now())
	for name, c := range map[string]struct {
		load  func() (int, error)
		limit uint64
	}{
		"List": {func() (int, error) {
			list, err := db.List(t.Context(), a)
			return len(list), err
		}, largeReports * perReport},
		"Past": {func() (int, error) {
			ps, _, err := db.Past(t.Context(), a, largeReports)
			return len(ps), err
		}, largeReports * (perReport + largeIntervals*perInterval)},
	} {
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		start := time.Now()
		n, err := c.load()
		took := time.Since(start)
		runtime.ReadMemStats(&after)
		used := after.TotalAlloc - before.TotalAlloc
		t.Logf("%s: %v instead of %v, %d KB allocated", name, took, full, used>>10)
		if err != nil || n != largeReports || used > c.limit || took > full/3 {
			t.Errorf("%s: %d reports, %v, %d bytes, limit %d: %v", name, n, took, used, c.limit, err)
		}
	}
	othersAnswer(t, db, a, b, full)
}

// othersAnswer loads the history of a again and again. Meanwhile, b and the probe must get their answers in less than
// limit.
func othersAnswer(t *testing.T, db *Store, a, b Vehicle, limit time.Duration) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		defer close(done)
		for ctx.Err() == nil {
			_, _ = db.List(ctx, a)
			_, _, _ = db.Past(ctx, a, largeReports)
		}
	}()
	for range 20 {
		start := time.Now()
		if err := db.Ready(t.Context()); err != nil {
			t.Error(err)
		}
		if list, err := db.List(t.Context(), b); err != nil || len(list) != 1 {
			t.Error(len(list), err)
		}
		if took := time.Since(start); took > limit {
			t.Error("another vehicle waited", took)
		}
	}
	cancel()
	<-done
}

// planOf explains how SQLite runs a query.
func planOf(t *testing.T, db *Store, query string, args ...any) []string {
	t.Helper()
	rows, err := db.db.QueryContext(t.Context(), "EXPLAIN QUERY PLAN "+query, args...)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var plan []string
	for rows.Next() {
		var id, parent, unused int
		var step string
		if err = rows.Scan(&id, &parent, &unused, &step); err != nil {
			t.Fatal(err)
		}
		plan = append(plan, step)
	}
	if err = rows.Err(); err != nil {
		t.Fatal(err)
	}
	return plan
}

// SQLite follows all pages of the result and the sources to a column behind them. This index has these columns.
func TestHistoryReadsOnlyTheIndexOfTheReports(t *testing.T) {
	sqliteOnly(t)
	db := openDB(t, t.TempDir())
	a, _ := vehicles(t)
	plan := planOf(t, db, "SELECT "+summaryFields+listed, rowsOf(a)...)
	if !strings.Contains(plan[0], "r USING COVERING INDEX vehicle_history") ||
		slices.Contains(plan, "USE TEMP B-TREE FOR ORDER BY") {
		t.Error(plan)
	}
}
