package store

import (
	"bytes"
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/tamcore/packtrace/internal/battery"
)

const correctedDay = "2025-11-30"

func wantCorrected(t *testing.T, db *Store, v Vehicle, id, want string) {
	t.Helper()
	e, _, err := db.Get(t.Context(), v, id, false)
	if err != nil || e.Corrected != want {
		t.Fatalf("correction %q, want %q: %v", e.Corrected, want, err)
	}
}

func correct(t *testing.T, db *Store, v Vehicle, id, day string) {
	t.Helper()
	if err := db.CorrectCapture(t.Context(), session(t, db, v), v, time.Now(), id, day); err != nil {
		t.Fatal(err)
	}
}

func TestCorrectionStaysBesideTheOriginal(t *testing.T) {
	db := openDB(t, t.TempDir())
	a, b := cars(t, db)
	id := seed(t, db, a, time.Now())
	before := stored(t, db, id)
	wantCorrected(t, db, a, id, "")
	correct(t, db, a, id, "2025-01-01")
	correct(t, db, a, id, correctedDay)
	wantCorrected(t, db, a, id, correctedDay)
	for _, day := range []string{"2024-01-01", ""} {
		if err := db.CorrectCapture(t.Context(), session(t, db, b), b, time.Now(), id, day); !errors.Is(err, sql.ErrNoRows) {
			t.Error("another vehicle changed the date", err)
		}
	}
	for _, day := range []string{"2025-02-30", "30.11.2025", "2025-11-30 10:00:00"} {
		if err := db.CorrectCapture(t.Context(), session(t, db, a), a, time.Now(), id, day); err == nil {
			t.Errorf("stored %q", day)
		}
	}
	wantCorrected(t, db, a, id, correctedDay)
	if !slices.EqualFunc(before, stored(t, db, id), bytes.Equal) {
		t.Error("the original changed")
	}
	correct(t, db, a, id, "")
	wantCorrected(t, db, a, id, "")
}

func TestCorrectionLifecycle(t *testing.T) {
	sqliteOnly(t)
	ctx := t.Context()
	db := openDB(t, t.TempDir())
	a, b := cars(t, db)
	id, other := seed(t, db, a, time.Now()), seed(t, db, b, time.Now())
	correct(t, db, a, id, correctedDay)
	correct(t, db, b, other, correctedDay)
	if _, err := db.Remove(ctx, a, id, ScopeSources, true); err != nil {
		t.Fatal(err)
	}
	wantCorrected(t, db, a, id, correctedDay)
	out := filepath.Join(t.TempDir(), "backup.db")
	if _, err := db.Backup(ctx, out); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Remove(ctx, a, id, ScopeReport, true); err != nil {
		t.Fatal(err)
	}
	var left int
	if err := db.db.QueryRowContext(ctx, "SELECT count(*) FROM captures").Scan(&left); err != nil || left != 1 {
		t.Fatal("the correction outlived its report", left, err)
	}
	wantCorrected(t, db, b, other, correctedDay)
	target := openDB(t, t.TempDir())
	if _, err := target.Restore(ctx, out); err != nil {
		t.Fatal(err)
	}
	wantCorrected(t, target, a, id, correctedDay)
	broken := editedBackup(t, "PRAGMA ignore_check_constraints=1",
		"INSERT INTO captures SELECT id,NULL,'yesterday',1 FROM reports")
	if _, err := Verify(ctx, broken, t.TempDir()); err == nil {
		t.Error("accepted a malformed capture date")
	}
}

// repeated saves n reports with the same source, except that report 1 has another one of equal length.
func repeated(t *testing.T, db *Store, v Vehicle, n int) []string {
	t.Helper()
	ids := make([]string, n)
	for i := range ids {
		r, raw := snapshot(t)
		if i == 1 {
			raw = []string{fmt.Sprintf("%0*d", len(raw[0]), 0)}
		}
		var err error
		at := time.Unix(1_700_000_000, 0).Add(time.Duration(i) * time.Hour)
		if ids[i], err = db.Save(t.Context(), v, at, r, assumed(t), raw, ""); err != nil {
			t.Fatal(err)
		}
	}
	return ids
}

func past(t *testing.T, db *Store, v Vehicle, limit, wantTotal int) []Past {
	t.Helper()
	got, total, err := db.Past(t.Context(), v, limit)
	if err != nil || total != wantTotal || len(got) != min(limit, wantTotal) {
		t.Fatal(len(got), total, err)
	}
	return got
}

func TestPastIsBoundedAndIsolated(t *testing.T) {
	ctx := t.Context()
	db := openDB(t, t.TempDir())
	a, b := cars(t, db)
	ids, foreign := repeated(t, db, a, 4), seed(t, db, b, time.Now())
	bounds, reading := Bounds{"segments/4", 1, 2}, battery.Dashboard{Start: 90, End: 12}
	for v, id := range map[Vehicle]string{a: ids[3], b: foreign} {
		if err := errors.Join(db.Confirm(ctx, session(t, db, v), v, time.Now(), id, bounds),
			db.SetDashboard(ctx, session(t, db, v), v, time.Now(), id, bounds, reading)); err != nil {
			t.Fatal(err)
		}
	}
	correct(t, db, a, ids[3], correctedDay)
	got := past(t, db, a, 3, 4)
	want := Past{Confirmed: []Bounds{bounds}, Readings: map[Bounds]battery.Dashboard{bounds: reading}}
	if n := got[0]; n.ID != ids[3] || n.Corrected != correctedDay || !reflect.DeepEqual(n.Confirmed, want.Confirmed) ||
		!reflect.DeepEqual(n.Readings, want.Readings) {
		t.Errorf("%+v", n)
	}
	if got[1].Confirmed != nil || got[1].Readings != nil {
		t.Error("notes of another report")
	}
	if other := past(t, db, b, 3, 1); other[0].ID != foreign || other[0].File != "" {
		t.Error("another vehicle", other)
	}
}

func TestPastFindsEqualFiles(t *testing.T) {
	db := openDB(t, t.TempDir())
	a, _ := vehicles(t)
	repeated(t, db, a, 4)
	got := past(t, db, a, 4, 4)
	if f := got[0].File; f == "" || got[1].File != f || got[3].File != f || got[2].File != "" {
		t.Errorf("files %q %q %q %q", f, got[1].File, got[2].File, got[3].File)
	}
}

func TestEqualFilesStayInsideOneVehicle(t *testing.T) {
	ctx := t.Context()
	db := openDB(t, t.TempDir())
	a, b := vehicles(t)
	seed(t, db, a, time.Now())
	seed(t, db, b, time.Now())
	mixed := append(past(t, db, a, 5, 1), past(t, db, b, 5, 1)...)
	if err := db.markCopies(ctx, a, mixed); err != nil || mixed[0].File != "" || mixed[1].File != "" {
		t.Error("matched the file of another vehicle", mixed[0].File, mixed[1].File, err)
	}
}

// The readings identify a recording, so its file is never read for this.
func TestLargeFilesAreNotCompared(t *testing.T) {
	db := openDB(t, t.TempDir())
	a, _ := vehicles(t)
	r, _ := snapshot(t)
	for size, want := range map[int]bool{maxCompared: true, maxCompared + 1: false} {
		raw := []string{fmt.Sprintf("%0*d", size, 0)}
		for range 2 {
			if _, err := db.Save(t.Context(), a, time.Now(), r, assumed(t), raw, ""); err != nil {
				t.Fatal(err)
			}
		}
		if got := past(t, db, a, 2, countReports(t, db)); (got[0].File != "") != want || got[0].File != got[1].File {
			t.Errorf("%d bytes: %q %q", size, got[0].File, got[1].File)
		}
	}
}

func countReports(t *testing.T, db *Store) int {
	t.Helper()
	var n int
	if err := db.db.QueryRowContext(t.Context(), "SELECT count(*) FROM reports").Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// A removed input is empty. Two empty inputs do not prove an equal recording.
func TestRemovedInputsAreNoDuplicates(t *testing.T) {
	db := openDB(t, t.TempDir())
	a, _ := vehicles(t)
	for range 2 {
		if _, err := db.Remove(t.Context(), a, seed(t, db, a, time.Now()), ScopeSources, true); err != nil {
			t.Fatal(err)
		}
	}
	if got := past(t, db, a, 5, 2); got[0].File != "" || got[1].File != "" {
		t.Error(got)
	}
}
