package store

import (
	"context"
	"database/sql"
	"errors"
	"testing"
	"time"
)

// OpenBackend is for the tests in store_test.
var OpenBackend = openBackend

// EndBeforeCommit calls end after the last statement of every write and waits until the transaction is rolled back.
func EndBeforeCommit(t *testing.T, end func()) {
	t.Helper()
	t.Cleanup(func() { beforeCommit = func(*sql.Tx) {} })
	beforeCommit = func(tx *sql.Tx) {
		end()
		for range 5000 {
			if _, err := tx.ExecContext(context.Background(), "SELECT 1"); errors.Is(err, sql.ErrTxDone) {
				return
			}
			time.Sleep(time.Millisecond)
		}
		t.Error("the end of the context did not roll the transaction back")
	}
}

func TestEndBeforeTheCommitKeepsItsReason(t *testing.T) {
	db := openDB(t, t.TempDir())
	v, _ := VehicleFor("TEST0000000000001")
	for name, c := range map[string]struct {
		end   func(context.CancelFunc) func()
		class string
		want  error
	}{
		"left": {func(cancel context.CancelFunc) func() { return cancel }, classCanceled, context.Canceled},
		"late": {func(context.CancelFunc) func() { return func() {} }, "timeout", context.DeadlineExceeded},
	} {
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		EndBeforeCommit(t, c.end(cancel))
		token, err := db.Unlock(ctx, v, "", time.Now())
		if !errors.Is(err, c.want) || ErrorClass(err) != c.class || IsBusy(err) {
			t.Errorf("%s: %v is %q", name, err, ErrorClass(err))
		}
		if _, err = db.Lookup(t.Context(), token, time.Now()); !errors.Is(err, sql.ErrNoRows) {
			t.Errorf("%s: the session exists: %v", name, err)
		}
		cancel()
	}
}

// Only the end of the request excuses a transaction that is already over.
func TestLostTransactionOfALiveRequestStaysAnError(t *testing.T) {
	db := openDB(t, t.TempDir())
	err := db.exclusive(t.Context(), "vehicle", func(tx *sql.Tx) error { return tx.Rollback() })
	if !errors.Is(err, sql.ErrTxDone) || ErrorClass(err) != plainError {
		t.Error(err)
	}
}
