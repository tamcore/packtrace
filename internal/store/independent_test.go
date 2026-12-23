package store

import (
	"database/sql"
	"errors"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/tamcore/packtrace/internal/battery"
)

func workshop(date string) battery.IndependentTest {
	return battery.IndependentTest{Date: date, Provider: "Example Battery Test"}
}

// session opens v with the stored credential, whether v has a password or not.
func session(t *testing.T, db *Store, v Vehicle) string {
	t.Helper()
	hash, err := db.Credential(t.Context(), v)
	if err != nil {
		t.Fatal(err)
	}
	token, err := db.Unlock(t.Context(), v, hash, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	return token
}

func enter(t *testing.T, db *Store, v Vehicle, e battery.IndependentTest) string {
	t.Helper()
	id, err := db.AddTest(t.Context(), session(t, db, v), v, time.Now(), e)
	if err != nil {
		t.Fatal(err)
	}
	return id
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
	a, b := vehicles(t)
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
	a, b := vehicles(t)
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

func TestEveryWriteNeedsALiveSession(t *testing.T) {
	ctx, now := t.Context(), time.Now()
	db := openDB(t, t.TempDir())
	a, b := vehicles(t)
	id := enter(t, db, a, workshop("2026-05-01"))
	closed, other := session(t, db, a), session(t, db, b)
	if err := db.Lock(ctx, closed); err != nil {
		t.Fatal(err)
	}
	// This comes last, because opening a vehicle removes expired sessions.
	expired, err := db.Unlock(ctx, a, "", now.Add(-TTL))
	if err != nil {
		t.Fatal(err)
	}
	for name, token := range map[string]string{"closed": closed, "other vehicle": other, "expired": expired,
		"unknown": "x", "none": ""} {
		if _, err := db.AddTest(ctx, token, a, now, workshop("2026-05-02")); !errors.Is(err, ErrDenied) {
			t.Errorf("%s: added, %v", name, err)
		}
		if err := db.UpdateTest(ctx, token, a, now, id, 1, workshop("2026-05-02")); !errors.Is(err, ErrDenied) {
			t.Errorf("%s: changed, %v", name, err)
		}
		if err := db.RemoveTest(ctx, token, a, now, id, 1); !errors.Is(err, ErrDenied) {
			t.Errorf("%s: deleted, %v", name, err)
		}
	}
	wantTests(t, db, a, workshop("2026-05-01"))
	if e, err := db.Test(ctx, a, id); err != nil || e.Revision != 1 {
		t.Error("revision changed", e, err)
	}
}

func TestStaleRevisionChangesNothing(t *testing.T) {
	ctx := t.Context()
	db := openDB(t, t.TempDir())
	a, _ := vehicles(t)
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
	a, b := vehicles(t)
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
	ctx := t.Context()
	db := openDB(t, t.TempDir())
	a, b := vehicles(t)
	enter(t, db, a, workshop("2026-05-01"))
	out := filepath.Join(t.TempDir(), "backup.db")
	if sum, err := db.Backup(ctx, out); err != nil || sum.Tests != 1 {
		t.Fatal(sum, err)
	}
	target := openDB(t, t.TempDir())
	enter(t, target, b, workshop("2026-05-09"))
	if sum, err := target.Restore(ctx, out); err != nil || sum.Tests != 1 {
		t.Fatal(sum, err)
	}
	wantTests(t, target, a, workshop("2026-05-01"))
	wantTests(t, target, b)
}

func TestUpgradeFromSchema8KeepsData(t *testing.T) {
	const before = 8
	dir := t.TempDir()
	a, _ := vehicles(t)
	id := seedSchema(t, dir, before, a)
	db := openDB(t, dir)
	wantTests(t, db, a)
	enter(t, db, a, workshop("2026-05-01"))
	wantTests(t, db, a, workshop("2026-05-01"))
	if e, raw, err := db.Get(t.Context(), a, id, true); err != nil || e.Kind != kindRecording || len(raw) != 2 {
		t.Fatal("report lost", err)
	}
	if hash, err := db.Credential(t.Context(), a); err != nil || hash == "" {
		t.Fatal("password lost", err)
	}
	assertLegacySession(t, db, a)
}
