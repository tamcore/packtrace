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
	id := seedReport(t, raw, a, "start", []byte("end"))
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

// seedReport inserts with the original columns, so it works on every schema version.
func seedReport(t *testing.T, raw *sql.DB, a Vehicle, first string, second []byte) string {
	t.Helper()
	const q = "INSERT INTO reports(id,vehicle,created,result,engine,first_export,second_export) VALUES(?,?,?,?,?,?,?)"
	id := randomID()
	result := `{"Kind":"` + kindRecording + `"}`
	if _, err := raw.Exec(q, id, a.Key, int64(42e9), []byte(result), "test", []byte(first), second); err != nil {
		t.Fatal(err)
	}
	return id
}

func TestUpgradePreservesData(t *testing.T) {
	sqliteOnly(t)
	for _, from := range []int{1, 2, 3, 4, 5, 6, 7} {
		t.Run(fmt.Sprintf("schema%d", from), func(t *testing.T) {
			ctx, dir := t.Context(), t.TempDir()
			a, _ := VehicleFor("TEST0000000000001")
			id := seedSchema(t, dir, from, a)
			db := openDB(t, dir)
			var n int
			if err := db.db.pool.QueryRow("PRAGMA user_version").Scan(&n); err != nil || n != len(migrations) {
				t.Fatal(n, err)
			}
			if _, src, err := db.Get(ctx, a, id, true); err != nil || !slices.Equal(src, rawPair()) {
				t.Fatal("originals lost", src, err)
			}
			assertLegacySession(t, db, a)
			nameAfterUpgrade(t, db, a, id)
			profileAfterUpgrade(t, db, a, id)
			wantCorrected(t, db, a, id, "")
			correct(t, db, a, id, correctedDay)
			_, err := db.Unlock(ctx, a, "", time.Now())
			if protected := errors.Is(err, ErrDenied); protected != (from >= 2) {
				t.Fatal("protection changed by upgrade", from, err)
			}
			want := Bounds{battery.Algorithm, 0, 900.5}
			if err = db.Confirm(ctx, session(t, db, a), a, time.Unix(43, 0), id, want); err != nil {
				t.Fatal(err)
			}
			reading := battery.Dashboard{Start: 97.5, End: 11}
			err = db.SetDashboard(ctx, session(t, db, a), a, time.Unix(44, 0), id, want, reading)
			if err != nil || db.Close() != nil {
				t.Fatal(err)
			}
			db = openDB(t, dir)
			if got, err := db.Confirmed(ctx, a, id); err != nil || !slices.Equal(got, []Bounds{want}) {
				t.Fatal("confirmation lost on reopen", got, err)
			}
			wantDashboard(t, db, a, id, want, &reading)
			wantCorrected(t, db, a, id, correctedDay)
			if _, err = db.db.pool.Exec("PRAGMA user_version=99"); err != nil {
				t.Fatal(err)
			}
			if err = migrate(db.db.pool); err == nil {
				t.Fatal("accepted newer schema")
			}
		})
	}
}
