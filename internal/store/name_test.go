package store

import (
	"database/sql"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/tamcore/packtrace/internal/battery"
)

const tripName = "Road trip 21.12.26"

func result(t *testing.T, db *Store, id string) string {
	t.Helper()
	var b []byte
	if err := db.db.pool.QueryRow("SELECT result FROM reports WHERE id=?", id).Scan(&b); err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// nameAfterUpgrade checks that upgraded reports start unnamed and keep a new name.
func nameAfterUpgrade(t *testing.T, db *Store, a Vehicle, id string) {
	t.Helper()
	e, _, err := db.Get(t.Context(), a, id, false)
	if err != nil || e.Name != "" || e.Label() != kindRecording {
		t.Fatal("upgraded report not unnamed", e, err)
	}
	if err = db.Rename(t.Context(), session(t, db, a), a, time.Now(), id, tripName); err != nil {
		t.Fatal(err)
	}
	if list, err := db.List(t.Context(), a); err != nil || len(list) != 1 || list[0].Name != tripName {
		t.Fatal("name not stored", list, err)
	}
}

func TestRename(t *testing.T) {
	ctx := t.Context()
	db := openDB(t, t.TempDir())
	a, _ := VehicleFor("TEST0000000000001")
	b, _ := VehicleFor("TEST0000000010001")
	src := rawPair()
	id, err := db.Save(ctx, a, time.Unix(42, 0), battery.Report{Kind: kindRecording}, assumed(t), src, tripName)
	if err != nil {
		t.Fatal(err)
	}
	before := result(t, db, id)
	list, err := db.List(ctx, a)
	if err != nil || len(list) != 1 || list[0].Name != tripName || list[0].Label() != tripName {
		t.Fatal("name missing from history", list, err)
	}
	if err = db.Rename(ctx, session(t, db, b), b, time.Now(), id, "Stolen"); !errors.Is(err, sql.ErrNoRows) {
		t.Fatal("renamed another vehicle's report", err)
	}
	if err = db.Rename(ctx, session(t, db, a), a, time.Now(), id, ""); err != nil {
		t.Fatal(err)
	}
	e, raw, err := db.Get(ctx, a, id, true)
	if err != nil || e.Name != "" || e.Label() != kindRecording || !slices.Equal(raw, src) {
		t.Fatal("clear failed or input changed", e, raw, err)
	}
	if result(t, db, id) != before {
		t.Fatal("original analysis changed")
	}
	if err = db.Rename(ctx, session(t, db, a), a, time.Now(), id, strings.Repeat("x", 81)); err == nil {
		t.Fatal("stored an over-long name")
	}
}
