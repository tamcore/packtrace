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

// A repeated CSV of an archive is known. The same CSV on its own stays a new report.
func TestImportOnceFindsEveryRecording(t *testing.T) {
	db := openDB(t, t.TempDir())
	a, b := cars(t, db)
	raw := []string{brctest.FromLong(shortDrive, time.Date(2026, 2, 3, 10, 0, 0, 0, time.UTC)).Long()}
	r, err := battery.Analyze(raw)
	if err != nil {
		t.Fatal(err)
	}
	u := Upload{Report: r, Profile: assumed(t), Raw: raw}
	once := u
	once.Once = true
	for i, c := range []struct {
		v     Vehicle
		u     Upload
		known bool
	}{{a, u, false}, {a, once, true}, {a, u, false}, {b, once, false}, {b, once, true}} {
		saved, err := db.Import(t.Context(), session(t, db, c.v), c.v, time.Now(), []Upload{c.u})
		if err != nil || saved[0].Known != c.known {
			t.Error(i, saved, err)
		}
	}
}

func TestImportBatch(t *testing.T) {
	ctx := t.Context()
	db := openDB(t, t.TempDir())
	a, b := cars(t, db)
	token := session(t, db, a)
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
	a, b := cars(t, db)
	other := seed(t, db, b, time.Now())
	all, err := db.Import(ctx, session(t, db, a), a, time.Now(), trips(t, 0, 1, 2))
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
	a, _ := cars(t, db)
	token := session(t, db, a)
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

// Both servers save the same recordings in another order at the same time.
func TestServersImportABatchOnce(t *testing.T) {
	one, two := servers(t)
	a, _ := cars(t, one)
	batch := trips(t, 0, 1, 2)
	back := slices.Clone(batch)
	slices.Reverse(back)
	first, second := session(t, one, a), session(t, two, a)
	saved := make([][]Saved, 8)
	tasks := make([]func(), len(saved))
	for i := range tasks {
		db, token, list := one, first, batch
		if i%2 == 1 {
			db, token, list = two, second, back
		}
		tasks[i] = func() {
			var err error
			if saved[i], err = db.Import(t.Context(), token, a, time.Now(), list); err != nil {
				t.Error(err)
			}
		}
	}
	together(tasks...)
	fresh, ids := 0, map[string]bool{}
	for i, list := range saved {
		if i%2 == 1 {
			slices.Reverse(list)
		}
		for j, s := range list {
			if ids[s.ID] = true; !s.Known {
				fresh++
			}
			if s.ID != saved[0][j].ID {
				t.Error("one recording has two reports")
			}
		}
	}
	if len(ids) != 3 || fresh != 3 || liveSources(t, one) != 3 {
		t.Fatal("saved more than once", len(ids), fresh)
	}
}

func TestBatchBackupAndRestore(t *testing.T) {
	sqliteOnly(t)
	db := openDB(t, t.TempDir())
	a, _ := cars(t, db)
	batch := trips(t, 0, 1)
	saved, err := db.Import(t.Context(), session(t, db, a), a, time.Now(), batch)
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
