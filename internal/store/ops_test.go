package store

import (
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/tamcore/packtrace/internal/battery"
)

const vinA, vinB = "TESTSAMESFX0A7K9W", "TESTSAMESFX0B7K9W"

func snapshot(t *testing.T) (battery.Report, []string) {
	t.Helper()
	raw, err := os.ReadFile("../../testdata/snapshot.txt")
	if err != nil {
		t.Fatal(err)
	}
	r, err := battery.Analyze([]string{string(raw)})
	if err != nil {
		t.Fatal(err)
	}
	return r, []string{string(raw)}
}

func seed(t *testing.T, db *Store, v Vehicle, at time.Time) string {
	t.Helper()
	r, raw := snapshot(t)
	id, err := db.Save(t.Context(), v, at, r, assumed(t), raw, "")
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func hasInputs(t *testing.T, db *Store, v Vehicle, id string) bool {
	t.Helper()
	_, raw, err := db.Get(t.Context(), v, id, true)
	if err != nil && !errors.Is(err, ErrExpired) {
		t.Fatal(err)
	}
	return err == nil && raw[0] != ""
}

func vehicles(t *testing.T) (Vehicle, Vehicle) {
	t.Helper()
	a, okA := VehicleFor(vinA)
	b, okB := VehicleFor(vinB)
	if !okA || !okB || a.Suffix != b.Suffix || a.Key == b.Key {
		t.Fatal("fixture VINs must share a suffix")
	}
	return a, b
}

func TestStats(t *testing.T) {
	db := openDB(t, t.TempDir())
	a, b := vehicles(t)
	now := time.Now()
	seed(t, db, a, now.Add(-time.Hour))
	seed(t, db, b, now.Add(-100*24*time.Hour))
	seed(t, db, b, now.Add(-400*24*time.Hour))
	got, err := db.Stats(t.Context(), now)
	if err != nil || len(got) != 4 {
		t.Fatal(got, err)
	}
	want := []int{1, 0, 1, 1}
	for i, bk := range got {
		if bk.Reports != want[i] || bk.WithInputs != want[i] || (want[i] > 0 && bk.InputBytes == 0) {
			t.Errorf("bucket %d: %+v", i, bk)
		}
	}
}

func TestExpireKeepsReports(t *testing.T) {
	ctx := t.Context()
	db := openDB(t, t.TempDir())
	a, b := vehicles(t)
	now := time.Now()
	old := seed(t, db, a, now.Add(-100*24*time.Hour))
	fresh := seed(t, db, b, now)
	cutoff := now.Add(-90 * 24 * time.Hour)
	n, size, err := db.Expire(ctx, cutoff, false)
	if err != nil || n != 1 || size == 0 {
		t.Fatal(n, size, err)
	}
	if !hasInputs(t, db, a, old) {
		t.Fatal("dry run changed data")
	}
	if n, _, err = db.Expire(ctx, cutoff, true); err != nil || n != 1 {
		t.Fatal(n, err)
	}
	if _, _, err = db.Get(ctx, a, old, true); !errors.Is(err, ErrExpired) {
		t.Fatal("expired inputs still loadable", err)
	}
	e, _, err := db.Get(ctx, a, old, false)
	if err != nil || !e.Expired || e.Kind == "" {
		t.Fatal("report not kept", e, err)
	}
	if !hasInputs(t, db, b, fresh) {
		t.Fatal("fresh inputs removed")
	}
	if list, _ := db.List(ctx, a); len(list) != 1 || !list[0].Expired {
		t.Fatal("history lost the expired report")
	}
	if n, _, _ = db.Expire(ctx, cutoff, true); n != 0 {
		t.Error("expired twice", n)
	}
}

func TestRemoveIsolatedBySuffix(t *testing.T) {
	ctx := t.Context()
	db := openDB(t, t.TempDir())
	a, b := vehicles(t)
	idA, idB := seed(t, db, a, time.Now()), seed(t, db, b, time.Now())
	if err := db.Confirm(ctx, session(t, db, b), b, time.Now(), idB, Bounds{"x", 1, 2}); err != nil {
		t.Fatal(err)
	}
	for _, scope := range []Scope{ScopeReport, ScopeSources} {
		if _, err := db.Remove(ctx, a, idB, scope, true); !errors.Is(err, sql.ErrNoRows) {
			t.Fatalf("%s: removed another vehicle's report: %v", scope, err)
		}
	}
	if !hasInputs(t, db, b, idB) {
		t.Fatal("other vehicle changed")
	}
	if size, err := db.Remove(ctx, b, idB, ScopeSources, false); err != nil || size == 0 {
		t.Fatal("dry run", size, err)
	}
	if _, err := db.Remove(ctx, b, idB, ScopeSources, true); err != nil {
		t.Fatal(err)
	}
	if _, _, err := db.Get(ctx, b, idB, true); !errors.Is(err, ErrExpired) {
		t.Fatal("sources kept", err)
	}
	if _, err := db.Remove(ctx, b, idB, ScopeReport, true); err != nil {
		t.Fatal(err)
	}
	if _, _, err := db.Get(ctx, b, idB, false); !errors.Is(err, sql.ErrNoRows) {
		t.Fatal("report kept", err)
	}
	if c, _ := db.Confirmed(ctx, b, idB); len(c) != 0 {
		t.Fatal("confirmations kept")
	}
	if _, _, err := db.Get(ctx, a, idA, true); err != nil {
		t.Fatal("same-suffix vehicle lost data", err)
	}
	if _, err := db.Remove(ctx, a, idA, Scope("all"), true); err == nil {
		t.Error("unknown scope accepted")
	}
}

func TestInterruptedRemoveRollsBack(t *testing.T) {
	ctx := t.Context()
	db := openDB(t, t.TempDir())
	a, _ := vehicles(t)
	id := seed(t, db, a, time.Now())
	if err := db.Confirm(ctx, session(t, db, a), a, time.Now(), id, Bounds{"x", 1, 2}); err != nil {
		t.Fatal(err)
	}
	reading := battery.Dashboard{Start: 90, End: 20}
	if err := db.SetDashboard(ctx, session(t, db, a), a, time.Now(), id, Bounds{}, reading); err != nil {
		t.Fatal(err)
	}
	const trap = "CREATE TRIGGER interrupt BEFORE DELETE ON reports BEGIN SELECT RAISE(ABORT,'interrupted'); END"
	if _, err := db.db.ExecContext(ctx, trap); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Remove(ctx, a, id, ScopeReport, true); err == nil {
		t.Fatal("interrupted delete reported success")
	}
	if c, err := db.Confirmed(ctx, a, id); err != nil || len(c) != 1 {
		t.Fatal("partial delete left inconsistent state", c, err)
	}
	if dashboardRows(t, db, id) != 1 {
		t.Fatal("partial delete removed dashboard readings")
	}
	if !hasInputs(t, db, a, id) {
		t.Fatal("report damaged")
	}
}

// The second Store mimics an operator CLI process next to a running server.
func TestLiveWALOperations(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	srv, cli := openDB(t, dir), openDB(t, dir)
	a, b := vehicles(t)
	now := time.Now()
	for range 5 {
		seed(t, srv, a, now.Add(-200*24*time.Hour))
	}
	keep := seed(t, srv, b, now)
	if _, err := os.Stat(filepath.Join(dir, "packtrace.db-wal")); err != nil {
		t.Fatal("expected a live WAL", err)
	}
	var wg sync.WaitGroup
	stop := make(chan struct{})
	errs := make(chan error, 64)
	wg.Go(func() {
		for {
			select {
			case <-stop:
				return
			default:
			}
			if _, err := srv.List(ctx, a); err != nil {
				errs <- err
			}
			if _, _, err := srv.Get(ctx, b, keep, true); err != nil {
				errs <- err
			}
		}
	})
	n, _, err := cli.Expire(ctx, now.Add(-90*24*time.Hour), false)
	if err != nil || n != 5 {
		t.Fatal("dry run on live WAL", n, err)
	}
	list, _ := srv.List(ctx, a)
	for _, e := range list {
		if _, err := cli.Remove(ctx, a, e.ID, ScopeReport, true); err != nil {
			t.Fatal(err)
		}
	}
	close(stop)
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Error("concurrent read failed", err)
	}
	if list, _ = srv.List(ctx, a); len(list) != 0 {
		t.Fatal("server still sees deleted reports")
	}
}

func TestBackupRestore(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	srv, cli := openDB(t, dir), openDB(t, dir)
	a, b := vehicles(t)
	id := seed(t, srv, a, time.Now())
	reading := battery.Dashboard{Start: 88, End: 14}
	if err := srv.SetDashboard(ctx, session(t, srv, a), a, time.Now(), id, Bounds{}, reading); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(t.TempDir(), "backup.db")
	if _, err := cli.Backup(ctx, out); err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Stat(out); err != nil || fi.Mode().Perm() != 0600 {
		t.Fatal("backup permissions", fi, err)
	}
	if _, err := cli.Backup(ctx, out); err == nil {
		t.Error("overwrote an existing backup")
	}
	sum, err := Verify(ctx, out, t.TempDir())
	if err != nil || sum.Reports != 1 || sum.Recalculated != 1 || sum.Version != len(migrations) {
		t.Fatal(sum, err)
	}
	seed(t, srv, b, time.Now())
	target := openDB(t, t.TempDir())
	if _, err = target.Restore(ctx, out); err != nil {
		t.Fatal(err)
	}
	if !hasInputs(t, target, a, id) {
		t.Fatal("restored report")
	}
	wantDashboard(t, target, a, id, Bounds{}, &reading)
	if list, _ := target.List(ctx, b); len(list) != 0 {
		t.Fatal("restore is not a point-in-time copy")
	}
}

func TestVerifyRejects(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	junk := filepath.Join(dir, "junk.db")
	if err := os.WriteFile(junk, []byte(strings.Repeat("not sqlite ", 100)), 0600); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{junk, filepath.Join(dir, "missing.db")} {
		if _, err := Verify(ctx, p, t.TempDir()); err == nil {
			t.Errorf("accepted %s", filepath.Base(p))
		}
	}
	if _, err := openDB(t, dir).Restore(ctx, junk); err == nil {
		t.Error("restored junk")
	}
	db := openDB(t, t.TempDir())
	a, _ := vehicles(t)
	id := seed(t, db, a, time.Now())
	const corrupt = "UPDATE reports SET first_export=? WHERE id=?"
	if _, err := db.db.ExecContext(ctx, corrupt, []byte("garbage"), id); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(t.TempDir(), "bad.db")
	if _, err := db.Backup(ctx, out); err == nil {
		t.Error("backup with unrecalculable inputs passed verification")
	}
}

func TestBackupAcceptsReportsFromOlderEngines(t *testing.T) {
	ctx := t.Context()
	db := openDB(t, t.TempDir())
	a, _ := vehicles(t)
	changed, rejected := seed(t, db, a, time.Now()), seed(t, db, a, time.Now())
	const older = "UPDATE reports SET engine='v0.0.1@old',result=? WHERE id=?"
	if _, err := db.db.ExecContext(ctx, older, []byte(`{"Kind":"Discharge"}`), changed); err != nil {
		t.Fatal(err)
	}
	const refused = "UPDATE reports SET engine='v0.0.1@old',first_export=? WHERE id=?"
	if _, err := db.db.ExecContext(ctx, refused, []byte("now refused"), rejected); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(t.TempDir(), "backup.db")
	sum, err := db.Backup(ctx, out)
	if err != nil || sum.Recalculated != 0 || sum.Changed != 2 {
		t.Fatal(sum, err)
	}
	if _, err = openDB(t, t.TempDir()).Restore(ctx, out); err != nil {
		t.Fatal(err)
	}
}
