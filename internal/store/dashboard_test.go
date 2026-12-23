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
	id, err := db.Save(ctx, a, time.Unix(42, 0), battery.Report{Kind: kindRecording}, []string{"raw"}, "")
	if err != nil {
		t.Fatal(err)
	}
	pair, iv := Bounds{}, Bounds{battery.Algorithm, 0, 900.5}
	wantDashboard(t, db, a, id, pair, nil)
	for _, d := range []battery.Dashboard{{Start: 90, End: 20}, {Start: 95, End: 15}} {
		if err = db.SetDashboard(ctx, a, id, pair, d, time.Unix(43, 0)); err != nil {
			t.Fatal(err)
		}
	}
	wantDashboard(t, db, a, id, pair, &battery.Dashboard{Start: 95, End: 15})
	wantDashboard(t, db, a, id, iv, nil)
	err = db.SetDashboard(ctx, b, id, pair, battery.Dashboard{Start: 1, End: 2}, time.Unix(43, 0))
	if !errors.Is(err, sql.ErrNoRows) {
		t.Fatal("wrote another vehicle's report", err)
	}
	wantDashboard(t, db, b, id, pair, nil)
	if e, _, err := db.Get(ctx, a, id, false); err != nil || e.Manual != nil || e.Kind != kindRecording {
		t.Fatal("original result changed", e, err)
	}
}
