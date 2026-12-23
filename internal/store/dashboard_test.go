package store

import (
	"database/sql"
	"errors"
	"testing"
	"time"

	"github.com/tamcore/packtrace/internal/battery"
)

func wantDashboard(t *testing.T, db *Store, v Vehicle, id string, b Bounds, want *battery.Dashboard) {
	t.Helper()
	got, err := db.Dashboard(t.Context(), v, id, b)
	if err != nil || (got == nil) != (want == nil) || (got != nil && *got != *want) {
		t.Fatal("unexpected readings", got, want, err)
	}
}

func TestDashboardReadings(t *testing.T) {
	ctx := t.Context()
	db := openDB(t, t.TempDir())
	a, _ := VehicleFor("TEST0000000000001")
	b, _ := VehicleFor("TEST0000000010001")
	id, err := db.Save(ctx, a, time.Unix(42, 0), battery.Report{Kind: kindRecording}, assumed(t),
		[]string{"raw"}, "")
	if err != nil {
		t.Fatal(err)
	}
	pair, iv := Bounds{}, Bounds{battery.Algorithm, 0, 900.5}
	wantDashboard(t, db, a, id, pair, nil)
	for _, d := range []battery.Dashboard{{Start: 90, End: 20}, {Start: 95, End: 15}} {
		if err = db.SetDashboard(ctx, session(t, db, a), a, time.Unix(43, 0), id, pair, d); err != nil {
			t.Fatal(err)
		}
	}
	wantDashboard(t, db, a, id, pair, &battery.Dashboard{Start: 95, End: 15})
	wantDashboard(t, db, a, id, iv, nil)
	err = db.SetDashboard(ctx, session(t, db, b), b, time.Unix(43, 0), id, pair, battery.Dashboard{Start: 1, End: 2})
	if !errors.Is(err, sql.ErrNoRows) {
		t.Fatal("wrote another vehicle's report", err)
	}
	wantDashboard(t, db, b, id, pair, nil)
	if e, _, err := db.Get(ctx, a, id, false); err != nil || e.Manual != nil || e.Kind != kindRecording {
		t.Fatal("original result changed", e, err)
	}
}

func dashboardRows(t *testing.T, db *Store, id string) int {
	t.Helper()
	var n int
	if err := db.db.QueryRowContext(t.Context(), "SELECT count(*) FROM dashboards WHERE report=?", id).
		Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// Dashboard readings are user input, not raw exports: source removal and retention keep them.
func TestRemoveHandlesDashboards(t *testing.T) {
	ctx := t.Context()
	db := openDB(t, t.TempDir())
	a, b := vehicles(t)
	idA, idB := seed(t, db, a, time.Now().Add(-100*day)), seed(t, db, b, time.Now().Add(-100*day))
	reading := battery.Dashboard{Start: 90, End: 20}
	for v, id := range map[Vehicle]string{a: idA, b: idB} {
		if err := db.SetDashboard(ctx, session(t, db, v), v, time.Now(), id, Bounds{}, reading); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.Remove(ctx, a, idB, ScopeReport, true); !errors.Is(err, sql.ErrNoRows) {
		t.Fatal("removed another vehicle's report", err)
	}
	if _, _, err := db.Expire(ctx, time.Now().Add(-90*day), true); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Remove(ctx, b, idB, ScopeSources, true); err != nil {
		t.Fatal(err)
	}
	wantDashboard(t, db, b, idB, Bounds{}, &reading)
	if _, err := db.Remove(ctx, b, idB, ScopeReport, true); err != nil {
		t.Fatal(err)
	}
	if dashboardRows(t, db, idB) != 0 {
		t.Fatal("dashboard readings outlived the report")
	}
	wantDashboard(t, db, a, idA, Bounds{}, &reading)
}
