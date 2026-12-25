package store

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// inFiles reports whether a file of the database contains the text.
func inFiles(t *testing.T, dir, text string) bool {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(dir, databaseFile+"*"))
	if err != nil || len(files) < 2 {
		t.Fatal("no database with a WAL", files, err)
	}
	found := false
	for _, name := range files {
		data, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		found = found || bytes.Contains(data, []byte(text))
	}
	return found
}

// docs/operations.md promises this, because the inputs can have coordinates.
func TestDeletedDataLeavesTheFiles(t *testing.T) {
	sqliteOnly(t)
	const input, provider = "synthetic coordinates", "Synthetic Workshop"
	ctx, now := t.Context(), time.Now()
	var a Vehicle
	for name, c := range map[string]struct {
		text   string
		remove func(db *Store, token, report, entry string) error
	}{
		"whole report": {input, func(db *Store, _, report, _ string) error {
			_, err := db.Remove(ctx, a, report, ScopeReport, true)
			return err
		}},
		"sources": {input, func(db *Store, _, report, _ string) error {
			_, err := db.Remove(ctx, a, report, ScopeSources, true)
			return err
		}},
		"retention": {input, func(db *Store, _, _, _ string) error {
			_, _, err := db.Expire(ctx, now.Add(time.Hour), true)
			return err
		}},
		"battery test": {provider, func(db *Store, token, _, entry string) error {
			return db.RemoveTest(ctx, token, a, now, entry, 1)
		}},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			db := openDB(t, dir)
			a, _ = cars(t, db)
			r, raw := snapshot(t)
			report, err := db.Save(ctx, a, now, r, assumed(t), []string{raw[0] + "\n" + input}, "")
			if err != nil {
				t.Fatal(err)
			}
			test := workshop("2026-05-01")
			test.Provider = provider
			entry, token := enter(t, db, a, test), session(t, db, a)
			if !inFiles(t, dir, c.text) {
				t.Fatal("the files never had the data")
			}
			if err = c.remove(db, token, report, entry); err != nil {
				t.Fatal(err)
			}
			if inFiles(t, dir, c.text) {
				t.Error("the files still have the deleted data")
			}
		})
	}
}

func TestDatabaseIsPrivateToItsUser(t *testing.T) {
	sqliteOnly(t)
	fresh, open := t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(open, databaseFile), nil, 0644); err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{fresh, open} {
		openDB(t, dir)
		if info, err := os.Stat(filepath.Join(dir, databaseFile)); err != nil || info.Mode().Perm() != 0600 {
			t.Error(info, err)
		}
	}
}
