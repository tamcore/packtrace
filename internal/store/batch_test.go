package store

import (
	"context"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/tamcore/packtrace/internal/battery"
	"github.com/tamcore/packtrace/internal/brctest"
)

// importOne saves one upload in the way of a request with one report.
func importOne(ctx context.Context, db *Store, token string, v Vehicle, now time.Time, r battery.Report,
	p battery.Profile, raw []string, name string) (string, error) {
	saved, err := db.Import(ctx, token, v, now, []Upload{{Report: r, Profile: p, Raw: raw, Name: name}})
	if err != nil {
		return "", err
	}
	return saved[0].ID, nil
}

func trips(t *testing.T, minutes ...int) []Upload {
	t.Helper()
	out := make([]Upload, len(minutes))
	for i, n := range minutes {
		start := time.Date(2026, 2, 3, 10, n, 0, 0, time.UTC)
		raw := []string{brctest.FromLong(shortDrive, start).BRC()}
		r, err := battery.Analyze(raw)
		if err != nil {
			t.Fatal(err)
		}
		out[i] = Upload{Report: r, Profile: assumed(t), Raw: raw}
	}
	return out
}

func unlocked(t *testing.T, db *Store, v Vehicle) string {
	t.Helper()
	token, err := db.Unlock(t.Context(), v, "", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	return token
}

func TestImportBatch(t *testing.T) {
	ctx := t.Context()
	db := openDB(t, t.TempDir())
	a, b := vehicles(t)
	token := unlocked(t, db, a)
	batch := trips(t, 0, 1, 2)
	first, err := db.Import(ctx, token, a, time.Now(), batch[:1])
	if err != nil {
		t.Fatal(err)
	}
	all, err := db.Import(ctx, token, a, time.Now(), append(slices.Clone(batch), batch[2]))
	if err != nil {
		t.Fatal(err)
	}
	ids := []string{first[0].ID, all[1].ID, all[2].ID}
	if want := []Saved{{ids[0], true}, {ids[1], false}, {ids[2], false}, {ids[2], true}}; first[0].Known ||
		!slices.Equal(all, want) {
		t.Fatal(first, all)
	}
	for i, u := range batch {
		if e, raw, err := db.Get(ctx, a, all[i].ID, true); err != nil || !slices.Equal(raw, u.Raw) || e.Native == nil {
			t.Error(i, "wrong report or bytes", err)
		}
		if _, _, err := db.Get(ctx, b, all[i].ID, false); err == nil {
			t.Error("another vehicle can read the report")
		}
	}
	list, err := db.List(ctx, a)
	if err != nil || len(list) != 3 || list[0].ID != ids[2] || list[1].ID != ids[1] {
		t.Fatal("the last upload of a batch must be on top", err)
	}
}

func TestDeletionKeepsRestOfBatch(t *testing.T) {
	ctx := t.Context()
	db := openDB(t, t.TempDir())
	a, b := vehicles(t)
	other := seed(t, db, b, time.Now())
	all, err := db.Import(ctx, unlocked(t, db, a), a, time.Now(), trips(t, 0, 1, 2))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Remove(ctx, a, all[1].ID, ScopeReport, true); err != nil {
		t.Fatal(err)
	}
	list, err := db.List(ctx, a)
	if err != nil || len(list) != 2 || !hasInputs(t, db, a, all[0].ID) || !hasInputs(t, db, a, all[2].ID) ||
		!hasInputs(t, db, b, other) {
		t.Fatal("a deletion changed another report", err)
	}
}

func TestImportBatchIsAtomic(t *testing.T) {
	ctx := t.Context()
	db := openDB(t, t.TempDir())
	a, _ := vehicles(t)
	token := unlocked(t, db, a)
	batch := trips(t, 0, 1)
	broken := append(slices.Clone(batch), Upload{Profile: batch[0].Profile})
	for name, call := range map[string]func() ([]Saved, error){
		"denied": func() ([]Saved, error) { return db.Import(ctx, "x", a, time.Now(), batch) },
		"last":   func() ([]Saved, error) { return db.Import(ctx, token, a, time.Now(), broken) },
	} {
		if got, err := call(); err == nil || got != nil {
			t.Error(name, got, err)
		}
		if list, err := db.List(ctx, a); err != nil || len(list) != 0 {
			t.Fatal(name, "left a part of the batch", len(list), err)
		}
	}
}

func TestBatchBackupAndRestore(t *testing.T) {
	db := openDB(t, t.TempDir())
	a, _ := vehicles(t)
	batch := trips(t, 0, 1)
	saved, err := db.Import(t.Context(), unlocked(t, db, a), a, time.Now(), batch)
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(t.TempDir(), "backup.db")
	if sum, err := db.Backup(t.Context(), file); err != nil || sum.Recalculated != 2 || sum.Changed != 0 {
		t.Fatal(sum, err)
	}
	other, _ := live(t)
	if _, err = other.Restore(t.Context(), file); err != nil {
		t.Fatal(err)
	}
	for i, s := range saved {
		if _, raw, err := other.Get(t.Context(), a, s.ID, true); err != nil || !slices.Equal(raw, batch[i].Raw) {
			t.Error("the original bytes changed", err)
		}
	}
}
