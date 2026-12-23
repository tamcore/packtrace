package store

import (
	"database/sql"
	"errors"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/tamcore/packtrace/internal/battery"
)

func TestConfirm(t *testing.T) {
	ctx := t.Context()
	db := openDB(t, t.TempDir())
	a, _ := VehicleFor("TEST0000000000001")
	b, _ := VehicleFor("TEST0000000010001")
	id, err := db.Save(ctx, a, time.Unix(42, 0), battery.Report{Kind: "Recording"}, []string{"raw"})
	if err != nil {
		t.Fatal(err)
	}
	want := Bounds{battery.Algorithm, 0, 900.5}
	for range 2 {
		if err = db.Confirm(ctx, a, id, want, time.Unix(43, 0)); err != nil {
			t.Fatal(err)
		}
	}
	if err = db.Confirm(ctx, b, id, want, time.Unix(43, 0)); !errors.Is(err, sql.ErrNoRows) {
		t.Fatal("confirmed another vehicle's report", err)
	}
	got, err := db.Confirmed(ctx, a, id)
	if err != nil || !slices.Equal(got, []Bounds{want}) {
		t.Fatal(got, err)
	}
	if got, err = db.Confirmed(ctx, b, id); err != nil || len(got) != 0 {
		t.Fatal("cross-VIN read", got, err)
	}
	e, _, err := db.Get(ctx, a, id, false)
	if err != nil || e.Kind != "Recording" {
		t.Fatal("original result changed", e, err)
	}
}

func TestMigrateFromFirstSchema(t *testing.T) {
	dir := t.TempDir()
	raw, err := sql.Open("sqlite", filepath.Join(dir, "packtrace.db"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = raw.Exec(schema); err != nil {
		t.Fatal(err)
	}
	if err = raw.Close(); err != nil {
		t.Fatal(err)
	}
	db := openDB(t, dir)
	var n int
	if err = db.db.QueryRow("PRAGMA user_version").Scan(&n); err != nil || n != 10 {
		t.Fatal(n, err)
	}
	if _, err = db.Confirmed(t.Context(), Vehicle{Key: "x"}, "y"); err != nil {
		t.Fatal(err)
	}
	if _, err = db.db.Exec("PRAGMA user_version=99"); err != nil {
		t.Fatal(err)
	}
	if err = migrate(db.db); err == nil {
		t.Fatal("accepted newer schema")
	}
}
