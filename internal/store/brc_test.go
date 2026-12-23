package store

import (
	"path/filepath"
	"slices"
	"strings"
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
	var text string
	if err := db.db.QueryRowContext(t.Context(), "SELECT result||profile||engine FROM reports").Scan(&text); err != nil {
		t.Fatal(err)
	}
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
