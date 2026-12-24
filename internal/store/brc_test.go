package store

import (
	"database/sql"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/tamcore/packtrace/internal/battery"
	"github.com/tamcore/packtrace/internal/brctest"
)

const shortDrive = "0;[8C.BMS] State of charge Display;80;%\n0;[8C.BMS] Total accumulated charge (kWh);2000;kWh\n" +
	"0;[8C.BMS] Total accumulated discharge (kWh);-3000;kWh\n60;[8C.BMS] State of charge Display;70;%\n" +
	"60;[8C.BMS] Total accumulated charge (kWh);2000;kWh\n60;[8C.BMS] Total accumulated discharge (kWh);-3008;kWh\n"

// nativeReport saves a recording that ends inside its last record.
func nativeReport(t *testing.T, db *Store, v Vehicle) (string, []string) {
	t.Helper()
	src := brctest.FromLong(shortDrive, time.Date(2026, 2, 3, 10, 0, 0, 0, time.UTC)).WithLocation().BRC()
	raw := []string{src[:len(src)-1]}
	r, err := battery.Analyze(raw)
	if err != nil || !r.Native.Cut {
		t.Fatal(err, r.Native)
	}
	id, err := db.Save(t.Context(), v, time.Now(), r, assumed(t), raw, "")
	if err != nil {
		t.Fatal(err)
	}
	return id, raw
}

func TestNativeStoredWithoutMetadata(t *testing.T) {
	db := openDB(t, t.TempDir())
	a, _ := vehicles(t)
	nativeReport(t, db, a)
	var result, profile, engine string
	if err := db.db.QueryRowContext(t.Context(), "SELECT result,profile,engine FROM reports").
		Scan(&result, &profile, &engine); err != nil {
		t.Fatal(err)
	}
	text := result + profile + engine
	for _, c := range brctest.Canaries {
		if strings.Contains(strings.ToLower(text), c) {
			t.Errorf("stored JSON contains the metadata %q", c)
		}
	}
}

func keptExactly(t *testing.T, db *Store, id string, raw []string) {
	t.Helper()
	a, b := vehicles(t)
	if e, got, err := db.Get(t.Context(), a, id, true); err != nil || !slices.Equal(got, raw) || !e.Native.Cut {
		t.Fatal("report or original bytes changed", err)
	}
	if _, _, err := db.Get(t.Context(), b, id, true); err == nil {
		t.Fatal("another vehicle with the same suffix can read the report")
	}
}

func TestNativeBackupAndRestore(t *testing.T) {
	sqliteOnly(t)
	db := openDB(t, t.TempDir())
	a, _ := vehicles(t)
	id, raw := nativeReport(t, db, a)
	keptExactly(t, db, id, raw)
	file := filepath.Join(t.TempDir(), "backup.db")
	if sum, err := db.Backup(t.Context(), file); err != nil || sum.Recalculated != 1 || sum.Changed != 0 {
		t.Fatal(sum, err)
	}
	other, _ := live(t)
	if sum, err := other.Restore(t.Context(), file); err != nil || sum.Recalculated != 1 {
		t.Fatal(sum, err)
	}
	keptExactly(t, other, id, raw)
}

func TestNativeRetentionAndDeletion(t *testing.T) {
	ctx := t.Context()
	db := openDB(t, t.TempDir())
	a, _ := vehicles(t)
	id, raw := nativeReport(t, db, a)
	size := int64(len(raw[0]))
	if n, freed, err := db.Expire(ctx, time.Now().Add(time.Hour), true); err != nil || n != 1 || freed != size {
		t.Fatal(n, freed, err)
	}
	if hasInputs(t, db, a, id) {
		t.Fatal("retention kept the recording")
	}
	id, _ = nativeReport(t, db, a)
	if freed, err := db.Remove(ctx, a, id, ScopeReport, true); err != nil || freed != size {
		t.Fatal(freed, err)
	}
	if _, _, err := db.Get(ctx, a, id, false); err == nil {
		t.Fatal("deletion kept the report")
	}
}

func TestImportNeedsLiveSession(t *testing.T) {
	ctx := t.Context()
	db := openDB(t, t.TempDir())
	a, b := vehicles(t)
	now := time.Now()
	r, raw := snapshot(t)
	tokens := map[string]string{"unknown": "x", "none": ""}
	for name, open := range map[string]struct {
		v  Vehicle
		at time.Time
	}{"other vehicle": {b, now}, "expired": {a, now.Add(-2 * TTL)}, "valid": {a, now}} {
		token, err := db.Unlock(ctx, open.v, "", open.at)
		if err != nil {
			t.Fatal(err)
		}
		tokens[name] = token
	}
	for name, token := range tokens {
		_, err := importOne(ctx, db, token, a, now, r, assumed(t), raw, "")
		if valid := name == "valid"; valid != (err == nil) || !valid && !errors.Is(err, ErrDenied) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if list, err := db.List(ctx, a); err != nil || len(list) != 1 {
		t.Fatal(list, err)
	}
}

// importer returns a function that imports one native recording into the vehicle.
func importer(t *testing.T, db *Store, v Vehicle, raw []string) func(name string) string {
	t.Helper()
	now := time.Now()
	token, err := db.Unlock(t.Context(), v, "", now)
	if err != nil {
		t.Fatal(err)
	}
	r, err := battery.Analyze(raw)
	if err != nil {
		t.Fatal(err)
	}
	return func(name string) string {
		t.Helper()
		id, err := importOne(t.Context(), db, token, v, now, r, assumed(t), raw, name)
		if err != nil {
			t.Error(err)
		}
		return id
	}
}

func liveSources(t *testing.T, db *Store) int {
	t.Helper()
	ages, err := db.Stats(t.Context(), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, b := range ages {
		n += b.WithInputs
	}
	return n
}

func TestNativeImportSavesOnce(t *testing.T) {
	ctx, dir := t.Context(), t.TempDir()
	db := openDB(t, dir)
	a, _ := vehicles(t)
	_, raw := nativeReport(t, openDB(t, t.TempDir()), a)
	save := importer(t, db, a, raw)
	first := save("")
	if save("") != first {
		t.Fatal("an equal import is the same report")
	}
	if _, err := db.Remove(ctx, a, first, ScopeSources, true); err != nil {
		t.Fatal(err)
	}
	second := save("")
	if second == first || save("") != second || !hasInputs(t, db, a, second) {
		t.Fatal("a report without its original file cannot replace a new import")
	}
	if _, err := db.Remove(ctx, a, first, ScopeReport, true); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	db = openDB(t, dir)
	if got := importer(t, db, a, raw)(""); got != second {
		t.Fatal("the deletion of an older report hides the active one", got)
	}
	if _, _, err := db.Get(ctx, a, first, false); !errors.Is(err, sql.ErrNoRows) {
		t.Fatal("a deleted report came back", err)
	}
	if n := liveSources(t, db); n != 1 {
		t.Fatal("live sources", n)
	}
	if _, err := db.Remove(ctx, a, second, ScopeReport, true); err != nil {
		t.Fatal(err)
	}
	if third := importer(t, db, a, raw)(""); third == first || third == second {
		t.Fatal("a deleted report ID was used again")
	}
}

func TestNativeImportNames(t *testing.T) {
	db := openDB(t, t.TempDir())
	a, _ := vehicles(t)
	// Save knows nothing of repeated imports, like the reports of an older release.
	older, raw := nativeReport(t, db, a)
	save := importer(t, db, a, raw)
	if save("") != older {
		t.Fatal("an older report of the same file is not found")
	}
	named := save(tripName)
	if named == older || save(tripName) != named || save("") != older {
		t.Fatal("a new name is a new report")
	}
	if err := db.Rename(t.Context(), session(t, db, a), a, time.Now(), older, "Renamed"); err != nil {
		t.Fatal(err)
	}
	if got := save(""); got != older && got != named || liveSources(t, db) != 2 {
		t.Fatal("a drop without a name must find a renamed report", got)
	}
}

func TestSimultaneousNativeImports(t *testing.T) {
	db := openDB(t, t.TempDir())
	a, _ := vehicles(t)
	_, raw := nativeReport(t, openDB(t, t.TempDir()), a)
	save := importer(t, db, a, raw)
	ids := make([]string, 8)
	var wait sync.WaitGroup
	for i := range ids {
		wait.Go(func() { ids[i] = save("") })
	}
	wait.Wait()
	if len(slices.Compact(ids)) != 1 || liveSources(t, db) != 1 {
		t.Fatal("saved more than once", ids)
	}
}

func TestImportNeverReturnsReportOfAnotherVehicle(t *testing.T) {
	db := openDB(t, t.TempDir())
	a, b := vehicles(t)
	foreign, raw := nativeReport(t, db, b)
	id := importer(t, db, a, raw)("")
	if id == foreign {
		t.Fatal("returned a report of another vehicle")
	}
	keptExactly(t, db, id, raw)
	if _, got, err := db.Get(t.Context(), b, foreign, true); err != nil || !slices.Equal(got, raw) {
		t.Fatal("changed the other report", err)
	}
}
