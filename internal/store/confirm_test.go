package store

import (
	"database/sql"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/tamcore/packtrace/internal/battery"
)

const kindRecording = "Recording"

func rawPair() []string { return []string{"start", "end"} }

func TestConfirm(t *testing.T) {
	ctx := t.Context()
	db := openDB(t, t.TempDir())
	a, _ := VehicleFor("TEST0000000000001")
	b, _ := VehicleFor("TEST0000000010001")
	id, err := db.Save(ctx, a, time.Unix(42, 0), battery.Report{Kind: kindRecording}, assumed(t),
		[]string{"raw"}, "")
	if err != nil {
		t.Fatal(err)
	}
	want := Bounds{battery.Algorithm, 0, 900.5}
	for range 2 {
		if err = db.Confirm(ctx, session(t, db, a), a, time.Unix(43, 0), id, want); err != nil {
			t.Fatal(err)
		}
	}
	if err = db.Confirm(ctx, session(t, db, b), b, time.Unix(43, 0), id, want); !errors.Is(err, sql.ErrNoRows) {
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
	if err != nil || e.Kind != kindRecording {
		t.Fatal("original result changed", e, err)
	}
}
