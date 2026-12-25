package store

import (
	"database/sql"
	"errors"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/tamcore/packtrace/internal/battery"
)

func workshop(date string) battery.IndependentTest {
	return battery.IndependentTest{Date: date, Provider: "Example Battery Test"}
}

// cars returns a vehicle of each of two accounts, whose VINs share their ending. It adds them if they are missing.
func cars(t *testing.T, db *Store) (Vehicle, Vehicle) {
	t.Helper()
	a, b := vehicles(t)
	return carOf(t, db, "driver-a", a), carOf(t, db, "driver-b", b)
}

func carOf(t *testing.T, db *Store, login string, car Vehicle) Vehicle {
	t.Helper()
	v := Vehicle{Suffix: car.Suffix}
	const query = "SELECT v.id,v.owner FROM vehicles v JOIN accounts a ON a.id=v.owner WHERE a.login=?"
	err := db.db.QueryRowContext(t.Context(), query, login).Scan(&v.Key, &v.Owner)
	if errors.Is(err, sql.ErrNoRows) {
		v.Key, v.Owner = randomID(), newReportID()
		put(t, db.db.pool, "INSERT INTO accounts VALUES(?,?,'user','',1,1)", v.Owner, login)
		put(t, db.db.pool, "INSERT INTO vehicles VALUES(?,?,?,?,1,NULL,1)", v.Key, v.Owner, car.Key, v.Suffix)
		return v
	}
	if err != nil {
		t.Fatal(err)
	}
	return v
}

// session opens a session of the owner. Nobody can have one for a VIN history.
func session(t *testing.T, db *Store, v Vehicle) string {
	t.Helper()
	if v.Owner == "" {
		return ""
	}
	return openSession(t, db, v.Owner, time.Now().Add(time.Hour))
}

func enter(t *testing.T, db *Store, v Vehicle, e battery.IndependentTest) string {
	t.Helper()
	if v.Owner == "" {
		return enterOld(t, db, v, e)
	}
	id, err := db.AddTest(t.Context(), session(t, db, v), v, time.Now(), e)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

// enterOld writes a test to a VIN history past the store, because only an earlier version could do it.
func enterOld(t *testing.T, db *Store, v Vehicle, e battery.IndependentTest) string {
	t.Helper()
	data, err := encodeTest(e)
	if err != nil {
		t.Fatal(err)
	}
	id := randomID()
	put(t, db.db.pool, "INSERT INTO independent_tests VALUES(?,NULL,?,?,1,?)", id, v.Key, time.Now().UnixNano(), data)
	return id
}

func rememberOld(t *testing.T, db *Store, v Vehicle, ref battery.Ref) {
	t.Helper()
	put(t, db.db.pool, "INSERT INTO profile_preferences VALUES(?,NULL,?,?,1)", v.Key, ref.ID, ref.Version)
}

// PostgreSQL refuses some of these texts. The others can name nothing.
func TestOnlyARandomIDFindsATest(t *testing.T) {
	ctx, db, now := t.Context(), openDB(t, t.TempDir()), time.Now()
	v, _ := cars(t, db)
	id := enter(t, db, v, workshop("2026-05-01"))
	token, before := session(t, db, v), state(t, db.db.pool)
	uses := map[string]func(token, id string) error{
		"a look": func(_, id string) error {
			_, err := db.Test(ctx, v, id)
			return err
		},
		"a change": func(token, id string) error {
			return db.UpdateTest(ctx, token, v, now, id, 1, workshop("2026-05-02"))
		},
		"a removal": func(token, id string) error { return db.RemoveTest(ctx, token, v, now, id, 1) },
	}
	for _, bad := range []string{"", " ", "x", "\x00", "\xff", id + "\x00", id + "\n", id[1:], id + "0",
		strings.ToUpper(id), strings.Repeat("a", 1<<20), newReportID(), randomID()} {
		for name, use := range uses {
			if err := use(token, bad); !errors.Is(err, sql.ErrNoRows) {
				t.Errorf("%s of %.60q: %v", name, bad, err)
			}
			if err := use("ended", bad); name != "a look" && !errors.Is(err, ErrDenied) {
				t.Errorf("%s of %.60q without a session: %v", name, bad, err)
			}
		}
	}
	wantState(t, db.db.pool, before)
	if err := uses["a change"](token, id); err != nil {
		t.Error("the right ID finds nothing", err)
	}
}

func wantTests(t *testing.T, db *Store, v Vehicle, want ...battery.IndependentTest) {
	t.Helper()
	list, err := db.Tests(t.Context(), v)
	if err != nil || len(list) != len(want) {
		t.Fatalf("got %d entries, want %d, %v", len(list), len(want), err)
	}
	for i, e := range list {
		if !reflect.DeepEqual(e.IndependentTest, want[i]) {
			t.Errorf("%d: got %+v, want %+v", i, e.IndependentTest, want[i])
		}
	}
}

func TestTestsAreSortedByTestDate(t *testing.T) {
	db := openDB(t, t.TempDir())
	a, b := cars(t, db)
	full := workshop("2026-05-01")
	full.Method, full.Window, full.Odometer, full.Health = "Bench", "100 to 5%", new(0), new(90.5)
	full.Net = battery.Pair{Current: new(69.7), New: new(77.0)}
	enter(t, db, a, workshop("2026-12-01"))
	enter(t, db, a, full)
	enter(t, db, b, workshop("2026-06-01"))
	wantTests(t, db, a, full, workshop("2026-12-01"))
	wantTests(t, db, b, workshop("2026-06-01"))
}

func TestTestsBelongToOneVehicle(t *testing.T) {
	ctx := t.Context()
	db := openDB(t, t.TempDir())
	a, b := cars(t, db)
	id, now := enter(t, db, a, workshop("2026-05-01")), time.Now()
	token := session(t, db, b)
	if _, err := db.Test(ctx, b, id); !errors.Is(err, sql.ErrNoRows) {
		t.Error("read across VINs", err)
	}
	if err := db.UpdateTest(ctx, token, b, now, id, 1, workshop("2026-05-02")); !errors.Is(err, sql.ErrNoRows) {
		t.Error("changed across VINs", err)
	}
	if err := db.RemoveTest(ctx, token, b, now, id, 1); !errors.Is(err, sql.ErrNoRows) {
		t.Error("deleted across VINs", err)
	}
	if n, err := db.RemoveTests(ctx, b, true); err != nil || n != 0 {
		t.Error(n, err)
	}
	wantTests(t, db, a, workshop("2026-05-01"))
}

func TestStaleRevisionChangesNothing(t *testing.T) {
	ctx := t.Context()
	db := openDB(t, t.TempDir())
	a, _ := cars(t, db)
	id, now := enter(t, db, a, workshop("2026-05-01")), time.Now()
	token := session(t, db, a)
	if err := db.UpdateTest(ctx, token, a, now, id, 1, workshop("2026-05-02")); err != nil {
		t.Fatal(err)
	}
	if err := db.UpdateTest(ctx, token, a, now, id, 1, workshop("2026-05-03")); !errors.Is(err, ErrStale) {
		t.Error("overwrote a newer entry", err)
	}
	if err := db.RemoveTest(ctx, token, a, now, id, 1); !errors.Is(err, ErrStale) {
		t.Error("deleted a newer entry", err)
	}
	if err := db.UpdateTest(ctx, token, a, now, id, 2, battery.IndependentTest{}); err == nil {
		t.Error("stored an invalid entry")
	}
	wantTests(t, db, a, workshop("2026-05-02"))
	if err := db.RemoveTest(ctx, token, a, now, id, 2); err != nil {
		t.Fatal(err)
	}
	wantTests(t, db, a)
}

func TestTestsSurviveReportDeletionAndRetention(t *testing.T) {
	ctx := t.Context()
	db := openDB(t, t.TempDir())
	a, b := cars(t, db)
	id := seed(t, db, a, time.Now().Add(-time.Hour))
	enter(t, db, a, workshop("2026-05-01"))
	enter(t, db, a, workshop("2026-05-02"))
	enter(t, db, b, workshop("2026-05-03"))
	if _, _, err := db.Expire(ctx, time.Now(), true); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Remove(ctx, a, id, ScopeReport, true); err != nil {
		t.Fatal(err)
	}
	if n, err := db.RemoveTests(ctx, a, false); err != nil || n != 2 {
		t.Fatal(n, err)
	}
	wantTests(t, db, a, workshop("2026-05-01"), workshop("2026-05-02"))
	if n, err := db.RemoveTests(ctx, a, true); err != nil || n != 2 {
		t.Fatal(n, err)
	}
	wantTests(t, db, a)
	wantTests(t, db, b, workshop("2026-05-03"))
}

func TestBackupKeepsTests(t *testing.T) {
	sqliteOnly(t)
	ctx := t.Context()
	db := openDB(t, t.TempDir())
	a, _ := cars(t, db)
	enter(t, db, a, workshop("2026-05-01"))
	out := filepath.Join(t.TempDir(), "backup.db")
	if sum, err := db.Backup(ctx, out); err != nil || sum.Tests != 1 {
		t.Fatal(sum, err)
	}
	target := openDB(t, t.TempDir())
	_, b := cars(t, target)
	enter(t, target, b, workshop("2026-05-09"))
	if sum, err := target.Restore(ctx, out); err != nil || sum.Tests != 1 {
		t.Fatal(sum, err)
	}
	wantTests(t, target, a, workshop("2026-05-01"))
	wantTests(t, target, b)
}
