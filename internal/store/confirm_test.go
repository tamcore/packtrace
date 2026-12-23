package store

import (
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/tamcore/packtrace/internal/battery"
)

const kindRecording = "Recording"

func TestConfirm(t *testing.T) {
	ctx := t.Context()
	db := openDB(t, t.TempDir())
	a, _ := VehicleFor("TEST0000000000001")
	b, _ := VehicleFor("TEST0000000010001")
	id, err := db.Save(ctx, a, time.Unix(42, 0), battery.Report{Kind: kindRecording}, []string{"raw"})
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
	if err != nil || e.Kind != kindRecording {
		t.Fatal("original result changed", e, err)
	}
}

func seedSchema(t *testing.T, dir string, version int, a Vehicle) string {
	t.Helper()
	raw, err := sql.Open("sqlite", filepath.Join(dir, "packtrace.db"))
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range migrations[:version] {
		if _, err = raw.Exec(m); err != nil {
			t.Fatal(err)
		}
	}
	old := &Store{raw}
	id, err := old.Save(t.Context(), a, time.Unix(42, 0), battery.Report{Kind: kindRecording}, []string{"start", "end"})
	if err != nil {
		t.Fatal(err)
	}
	if version >= 2 {
		hash := HashPassword("synthetic passphrase 1")
		if _, err = raw.Exec("INSERT INTO credentials VALUES(?,?)", a.Key, hash); err != nil {
			t.Fatal(err)
		}
	}
	if _, err = raw.Exec("INSERT INTO sessions(digest,vehicle,suffix,expires) VALUES(?,?,?,?)",
		digest("live"), a.Key, a.Suffix, time.Now().Add(TTL).Unix()); err != nil {
		t.Fatal(err)
	}
	if err = raw.Close(); err != nil {
		t.Fatal(err)
	}
	return id
}

func assertLegacySession(t *testing.T, db *Store, a Vehicle) {
	t.Helper()
	if v, err := db.Lookup(t.Context(), "live", time.Now()); err != nil || v.Key != a.Key || v.VIN != "" {
		t.Fatal("open session lost", v, err)
	}
}

func TestUpgradePreservesData(t *testing.T) {
	for _, from := range []int{1, 2, 3} {
		t.Run(fmt.Sprintf("schema%d", from), func(t *testing.T) {
			ctx, dir := t.Context(), t.TempDir()
			a, _ := VehicleFor("TEST0000000000001")
			id := seedSchema(t, dir, from, a)
			db := openDB(t, dir)
			var n int
			if err := db.db.QueryRow("PRAGMA user_version").Scan(&n); err != nil || n != len(migrations) {
				t.Fatal(n, err)
			}
			if _, src, err := db.Get(ctx, a, id, true); err != nil || !slices.Equal(src, []string{"start", "end"}) {
				t.Fatal("originals lost", src, err)
			}
			assertLegacySession(t, db, a)
			_, err := db.Unlock(ctx, a, "", time.Now())
			if protected := errors.Is(err, ErrDenied); protected != (from >= 2) {
				t.Fatal("protection changed by upgrade", from, err)
			}
			want := Bounds{battery.Algorithm, 0, 900.5}
			if err = db.Confirm(ctx, a, id, want, time.Unix(43, 0)); err != nil || db.Close() != nil {
				t.Fatal(err)
			}
			db = openDB(t, dir)
			if got, err := db.Confirmed(ctx, a, id); err != nil || !slices.Equal(got, []Bounds{want}) {
				t.Fatal("confirmation lost on reopen", got, err)
			}
			if _, err = db.db.Exec("PRAGMA user_version=99"); err != nil {
				t.Fatal(err)
			}
			if err = migrate(db.db); err == nil {
				t.Fatal("accepted newer schema")
			}
		})
	}
}
