package store

import (
	"database/sql"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestReady(t *testing.T) {
	sqliteOnly(t)
	dir := t.TempDir()
	db, other := openDB(t, dir), openDB(t, dir)
	if err := db.Ready(t.Context()); err != nil {
		t.Fatal(err)
	}
	if left, _ := filepath.Glob(filepath.Join(dir, "ready-*")); len(left) != 0 {
		t.Fatal("probe file left behind", left)
	}
	if _, err := other.db.pool.Exec("BEGIN IMMEDIATE"); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	if err := db.Ready(t.Context()); err == nil {
		t.Fatal("ready while another process holds the write lock")
	}
	if d := time.Since(start); d > 2*time.Second {
		t.Fatal("check not bounded", d)
	}
	if _, err := other.db.pool.Exec("ROLLBACK"); err != nil {
		t.Fatal(err)
	}
	if err := db.Ready(t.Context()); err != nil {
		t.Fatal("did not recover", err)
	}
	var wait int
	if err := db.db.pool.QueryRow("PRAGMA busy_timeout").Scan(&wait); err != nil || wait != busyTimeout {
		t.Fatal("check changed the busy timeout of normal queries", wait, err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	if err := db.Ready(t.Context()); err == nil {
		t.Fatal("ready with a closed database")
	}
}

func TestReadyNeedsWritableVolume(t *testing.T) {
	sqliteOnly(t)
	if os.Geteuid() == 0 {
		t.Skip("root ignores directory permissions")
	}
	dir := t.TempDir()
	db := openDB(t, dir)
	if err := os.Chmod(dir, 0500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0700) })
	if err := db.Ready(t.Context()); err == nil {
		t.Fatal("ready without a writable volume")
	}
}

// scripts/smoke-container.sh covers the behavior, because a test cannot take away the temporary directory of its host.
func TestTemporaryDataStaysInMemory(t *testing.T) {
	sqliteOnly(t)
	dir := t.TempDir()
	db := openDB(t, dir)
	backup, err := openReadOnly(filepath.Join(dir, databaseFile))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = backup.Close() }()
	for name, pool := range map[string]*sql.DB{"store": db.db.pool, "read-only": backup} {
		const memory = 2
		var mode int
		if err = pool.QueryRowContext(t.Context(), "PRAGMA temp_store").Scan(&mode); err != nil || mode != memory {
			t.Error(name, mode, err)
		}
	}
}
