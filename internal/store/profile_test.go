package store

import (
	"bytes"
	"database/sql"
	"errors"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/tamcore/packtrace/internal/battery"
)

func assumed(t *testing.T) battery.Profile {
	t.Helper()
	p, err := battery.Shipped.Apply(battery.Shipped.Default, battery.ByDefault)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// pack returns a synthetic profile. Without a value it has no capacity reference.
func pack(id string, value float64, how battery.Provenance) battery.Profile {
	p := battery.Profile{Variant: battery.Ref{ID: id, Version: 1},
		Mapping: battery.Ref{ID: "synthetic-map", Version: 2}, Provenance: how}
	if value > 0 {
		p.Capacity = &battery.Capacity{Value: value, Unit: "kWh", Kind: battery.Net, Source: "synthetic"}
	}
	return p
}

func wantProfile(t *testing.T, db *Store, v Vehicle, id string, want battery.Profile) {
	t.Helper()
	e, _, err := db.Get(t.Context(), v, id, false)
	if err != nil || !reflect.DeepEqual(e.Profile, want) {
		t.Fatalf("got %+v, want %+v, %v", e.Profile, want, err)
	}
}

func wantPreference(t *testing.T, db *Store, v Vehicle, want *battery.Ref) {
	t.Helper()
	got, err := db.Preference(t.Context(), v)
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v, %v", got, want, err)
	}
}

func stored(t *testing.T, db *Store, id string) [][]byte {
	t.Helper()
	out := make([][]byte, 4)
	const q = "SELECT result,profile,first_export,second_export FROM reports WHERE id=?"
	if err := db.db.QueryRowContext(t.Context(), q, id).Scan(&out[0], &out[1], &out[2], &out[3]); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestPreferenceChangeKeepsReports(t *testing.T) {
	ctx, dir := t.Context(), t.TempDir()
	db := openDB(t, dir)
	a, b := vehicles(t)
	packA, packB := pack("synthetic-a", 50, battery.Confirmed), pack("synthetic-b", 0, battery.Confirmed)
	r := battery.Report{Kind: kindRecording}
	wantPreference(t, db, a, nil)
	if err := db.Remember(ctx, session(t, db, a), a, time.Now(), packA.Variant); err != nil {
		t.Fatal(err)
	}
	first, err := db.Save(ctx, a, time.Unix(42, 0), r, packA, []string{"\xef\xbb\xbfa\r\n", "b\n\x00"}, "")
	if err != nil {
		t.Fatal(err)
	}
	before := stored(t, db, first)
	if err = db.Remember(ctx, session(t, db, a), a, time.Now(), packB.Variant); err != nil {
		t.Fatal(err)
	}
	second, err := db.Save(ctx, a, time.Unix(43, 0), r, packB, rawPair(), "")
	if err != nil || db.Close() != nil {
		t.Fatal(err)
	}
	db = openDB(t, dir)
	wantProfile(t, db, a, first, packA)
	wantProfile(t, db, a, second, packB)
	wantPreference(t, db, a, &packB.Variant)
	wantPreference(t, db, b, nil)
	if found, err := db.RemovePreference(ctx, b); err != nil || found {
		t.Fatal("cleared a preference of another vehicle", found, err)
	}
	if found, err := db.RemovePreference(ctx, a); err != nil || !found {
		t.Fatal(found, err)
	}
	wantPreference(t, db, a, nil)
	for i, want := range before {
		if !bytes.Equal(stored(t, db, first)[i], want) {
			t.Error("stored column changed", i)
		}
	}
}

func TestSaveNeedsProfile(t *testing.T) {
	ctx := t.Context()
	db := openDB(t, t.TempDir())
	a, _ := vehicles(t)
	for _, p := range []battery.Profile{{}, {Provenance: battery.Legacy}, pack("synthetic-a", 50, "guessed")} {
		if _, err := db.Save(ctx, a, time.Now(), battery.Report{}, p, rawPair(), ""); err == nil {
			t.Errorf("saved with profile %+v", p)
		}
	}
	trap(t, db, "AFTER INSERT", "reports")
	if _, err := db.Save(ctx, a, time.Now(), battery.Report{}, assumed(t), rawPair(), ""); err == nil {
		t.Fatal("failed import reported success")
	}
	if list, err := db.List(ctx, a); err != nil || len(list) != 0 {
		t.Fatal("failed import left data", list, err)
	}
	wantPreference(t, db, a, nil)
}

func TestRemoveHandlesProfiles(t *testing.T) {
	ctx := t.Context()
	db := openDB(t, t.TempDir())
	a, b := vehicles(t)
	ref := assumed(t).Variant
	first, last, other := seed(t, db, a, time.Now()), seed(t, db, a, time.Now()), seed(t, db, b, time.Now())
	for _, v := range []Vehicle{a, b} {
		if err := db.Remember(ctx, session(t, db, v), v, time.Now(), ref); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.Remove(ctx, a, first, ScopeReport, true); err != nil {
		t.Fatal(err)
	}
	wantPreference(t, db, a, &ref)
	if _, err := db.Remove(ctx, a, last, ScopeSources, true); err != nil {
		t.Fatal(err)
	}
	if _, _, err := db.Expire(ctx, time.Now().Add(time.Hour), true); err != nil {
		t.Fatal(err)
	}
	wantProfile(t, db, a, last, assumed(t))
	if _, err := db.Remove(ctx, a, last, ScopeReport, true); err != nil {
		t.Fatal(err)
	}
	if _, _, err := db.Get(ctx, a, last, false); !errors.Is(err, sql.ErrNoRows) {
		t.Fatal(err)
	}
	wantPreference(t, db, a, nil)
	wantPreference(t, db, b, &ref)
	wantProfile(t, db, b, other, assumed(t))
}

func TestBackupKeepsProfiles(t *testing.T) {
	sqliteOnly(t)
	ctx := t.Context()
	db := openDB(t, t.TempDir())
	a, b := vehicles(t)
	r, raw := snapshot(t)
	newer := pack("synthetic-newer", 50, battery.ByHand)
	id, err := db.Save(ctx, a, time.Now(), r, newer, raw, "")
	if err != nil {
		t.Fatal(err)
	}
	seed(t, db, b, time.Now())
	if err = db.Remember(ctx, session(t, db, a), a, time.Now(), newer.Variant); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(t.TempDir(), "backup.db")
	sum, err := db.Backup(ctx, out)
	if err != nil || sum.Unknown != 1 || sum.Recalculated != 1 || sum.Changed != 0 {
		t.Fatal("a profile of another release must not fail the backup", sum, err)
	}
	target := openDB(t, t.TempDir())
	if _, err = target.Restore(ctx, out); err != nil {
		t.Fatal(err)
	}
	wantProfile(t, target, a, id, newer)
	wantPreference(t, target, a, &newer.Variant)
}

// profileAfterUpgrade checks that an old report has the explicit marker and no model, and that nothing is remembered.
func profileAfterUpgrade(t *testing.T, db *Store, a Vehicle, id string) {
	t.Helper()
	wantProfile(t, db, a, id, battery.Profile{Provenance: battery.Legacy})
	wantPreference(t, db, a, nil)
	if got := string(stored(t, db, id)[1]); got != legacyProfile {
		t.Fatalf("marker %q", got)
	}
}

func TestUnknownVehicleSurvivesBackup(t *testing.T) {
	sqliteOnly(t)
	ctx := t.Context()
	db := openDB(t, t.TempDir())
	a, _ := vehicles(t)
	p, err := battery.Shipped.Unidentified(assumed(t).Mapping)
	if err != nil {
		t.Fatal(err)
	}
	r, raw := snapshot(t)
	id, err := db.Save(ctx, a, time.Now(), r, p, raw, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Backup(ctx, filepath.Join(t.TempDir(), "backup.db")); err != nil {
		t.Fatal(err)
	}
	wantProfile(t, db, a, id, p)
}

// everyVersion saves one scan with each shipped version. Only version 3 accepts its displayed charge.
func everyVersion(t *testing.T, db *Store, v Vehicle) map[string]battery.Report {
	t.Helper()
	raw := []string{"[8C.BMS] State of charge Display: 100.03 %\n[8C.BMS] DC Battery voltage: 380 V"}
	out := map[string]battery.Report{}
	for _, shipped := range battery.Shipped.Variants {
		p, err := battery.Shipped.Apply(shipped.Ref, battery.Confirmed)
		if err != nil {
			t.Fatal(err)
		}
		r, err := battery.Shipped.Analyze(raw, p)
		if err != nil || (r.End.Display == "100.0") != (shipped.Version == 3) {
			t.Fatal(shipped.Ref, err, r.End.Display)
		}
		id, err := db.Save(t.Context(), v, time.Now(), r, p, raw, "")
		if err != nil {
			t.Fatal(err)
		}
		out[id] = r
	}
	return out
}

func TestEveryVersionSurvivesBackup(t *testing.T) {
	sqliteOnly(t)
	ctx := t.Context()
	db := openDB(t, t.TempDir())
	a, _ := vehicles(t)
	want := everyVersion(t, db, a)
	file := filepath.Join(t.TempDir(), "backup.db")
	if sum, err := db.Backup(ctx, file); err != nil || sum.Recalculated != len(want) || sum.Changed+sum.Unknown != 0 {
		t.Fatal(sum, err)
	}
	other, _ := live(t)
	if sum, err := other.Restore(ctx, file); err != nil || sum.Recalculated != len(want) {
		t.Fatal(sum, err)
	}
	for id, r := range want {
		e, files, err := other.Get(ctx, a, id, true)
		if err != nil {
			t.Fatal(err)
		}
		again, err := battery.Shipped.Analyze(files, e.Profile)
		if err != nil || !reflect.DeepEqual(e.Report, r) || !reflect.DeepEqual(again, r) {
			t.Errorf("%s: %v\n%+v\n%+v", e.Profile.Variant, err, e.Report, again)
		}
	}
}
