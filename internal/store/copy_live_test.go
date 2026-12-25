package store

import (
	"strings"
	"testing"
	"time"
)

// A lock in the target stops the copy in the middle, so that the write to the source comes before its end.
func TestCopyRefusesASourceInUse(t *testing.T) {
	ctx, dir := t.Context(), t.TempDir()
	dsn := postgresOnly(t, dir)
	fullData(t, dir)
	source, target := openLite(t, dir), openDB(t, dir)
	a, _ := vehicles(t)
	tx, err := target.db.pool.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	if _, err = tx.ExecContext(ctx, "LOCK TABLE reports IN ACCESS EXCLUSIVE MODE"); err != nil {
		t.Fatal(err)
	}
	result := make(chan error, 1)
	go func() {
		_, err := CopyToPostgres(ctx, dir, dsn, true)
		result <- err
	}()
	const blocked = "SELECT 'x' FROM pg_locks WHERE NOT granted AND relation='reports'::regclass"
	for len(lines(t, target.db, blocked)) == 0 {
		select {
		case err = <-result:
			t.Fatal("the copy did not wait for the lock", err)
		case <-time.After(10 * time.Millisecond):
		}
	}
	seed(t, source, a, time.Now())
	if err = tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	if err = <-result; err == nil || !strings.Contains(err.Error(), "the source changed") {
		t.Error("copied a source in use", err)
	}
	for _, table := range copiedTables {
		if n := rowCount(t, target, table.name); n != 0 {
			t.Error("the refused copy left rows in", table.name, n)
		}
	}
}
