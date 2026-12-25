package store

import (
	"os"
	"path/filepath"
	"testing"
)

// A rejected backup must not upgrade a database that this version can read.
func TestRejectedBackupLeavesAnOlderDatabase(t *testing.T) {
	sqliteOnly(t)
	dir, junk := t.TempDir(), filepath.Join(t.TempDir(), "junk.db")
	if err := os.WriteFile(junk, []byte("no backup"), 0600); err != nil {
		t.Fatal(err)
	}
	old := openRaw(t, dir)
	for _, m := range migrations[:accountSchema] {
		put(t, old, m)
	}
	if err := old.Close(); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, databaseFile)
	before, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if _, aside, err := RestoreInto(t.Context(), dir, junk); err == nil || aside != "" {
		t.Error("restored a file that is no backup", aside, err)
	}
	after, err := os.ReadFile(file)
	left, failed := os.ReadDir(dir)
	if err != nil || failed != nil || string(after) != string(before) || len(left) != 1 {
		t.Error("the older database changed", len(left), err, failed)
	}
	db, _ := live(t)
	good := filepath.Join(t.TempDir(), "good.db")
	if _, err = db.Backup(t.Context(), good); err != nil {
		t.Fatal(err)
	}
	if sum, aside, err := RestoreInto(t.Context(), dir, good); err != nil || aside != "" || sum.Reports != 1 {
		t.Error("a good backup must replace it", sum, aside, err)
	}
}
