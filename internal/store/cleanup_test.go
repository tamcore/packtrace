package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"testing"
	"time"
)

// cleanUps has the methods that also delete the ended rows of other vehicles, by their table.
var cleanUps = map[string]func(context.Context, *Store, Vehicle) error{
	"sessions": func(ctx context.Context, db *Store, v Vehicle) error {
		_, err := db.Unlock(ctx, v, "", time.Now())
		return err
	},
	"setup_codes": func(ctx context.Context, db *Store, v Vehicle) error {
		_, err := db.IssueSetupCode(ctx, v, time.Now())
		return err
	},
}

// A slow write of one vehicle holds an ended row. SQLite has one writer.
func TestCleanUpDoesNotWaitForAnotherVehicle(t *testing.T) {
	const ended = "ended"
	for table, write := range cleanUps {
		t.Run(table, func(t *testing.T) {
			dir := t.TempDir()
			postgresOnly(t, dir)
			db := openDB(t, dir)
			a, b := vehicles(t)
			put(t, db.db.pool, "INSERT INTO sessions VALUES(?,?,?,1,'')", digest(ended), a.Key, a.Suffix)
			put(t, db.db.pool, "INSERT INTO setup_codes VALUES(?,?,1)", a.Key, codeDigest(ended))
			undo := errors.New("undo")
			err := db.exclusive(t.Context(), a.Key, func(tx *sql.Tx) error {
				if _, err := tx.ExecContext(t.Context(), "DELETE FROM "+table+" WHERE vehicle=?", a.Key); err != nil {
					return err
				}
				ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
				defer cancel()
				return errors.Join(undo, write(ctx, db, b))
			})
			if err.Error() != undo.Error() {
				t.Error("waited for the other vehicle:", err)
			}
			if n := rowCount(t, db, table); n != 2 {
				t.Error(n, "rows, want the ended and the new one")
			}
			if _, err = db.Lookup(t.Context(), ended, time.Now()); !errors.Is(err, sql.ErrNoRows) {
				t.Error("the ended session opens the vehicle:", err)
			}
			if ok, err := db.SetupCodeValid(t.Context(), a, ended, time.Now()); ok || err != nil {
				t.Error("the ended code is valid:", err)
			}
			if err = write(t.Context(), db, b); err != nil {
				t.Error(err)
			}
			if rows := lines(t, db.db, "SELECT vehicle FROM "+table+" WHERE expires=1"); len(rows) != 0 {
				t.Error("the next clean-up left", rows)
			}
		})
	}
}

// Each clean-up can find the rows in another order.
func TestSimultaneousCleanUpsKeepLiveRows(t *testing.T) {
	const cars, ended = 8, 500
	dir := t.TempDir()
	postgresOnly(t, dir)
	db := openDB(t, dir)
	a, b := vehicles(t)
	live := session(t, db, a)
	code, err := db.IssueSetupCode(t.Context(), a, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	for range rounds {
		put(t, db.db.pool, "INSERT INTO sessions SELECT md5(random()::text||n),'car '||n%?::int,'0001',1,'' "+
			"FROM generate_series(1,?::int) n", cars, cars*ended)
		put(t, db.db.pool, "INSERT INTO setup_codes SELECT 'old '||n,'x',1 FROM generate_series(1,?::int) n "+
			"ON CONFLICT DO NOTHING", ended)
		tasks := make([]func(), 0, len(cleanUps)*cars)
		for i := range cars {
			for table, write := range cleanUps {
				tasks = append(tasks, func() {
					if err := write(t.Context(), db, Vehicle{Key: fmt.Sprintf("car %d", i), Suffix: "0001"}); err != nil {
						t.Error(table, err)
					}
				})
			}
		}
		together(tasks...)
	}
	for table, write := range cleanUps {
		if err := write(t.Context(), db, b); err != nil {
			t.Error(err)
		}
		if n := len(lines(t, db.db, "SELECT vehicle FROM "+table+" WHERE expires=1")); n != 0 {
			t.Error(n, "ended rows left in", table)
		}
	}
	if n, want := rowCount(t, db, "sessions"), rounds*cars+2; n != want {
		t.Error(n, "sessions, want", want)
	}
	if n := rowCount(t, db, "setup_codes"); n != cars+2 {
		t.Error(n, "setup codes, want", cars+2)
	}
	if v, err := db.Lookup(t.Context(), live, time.Now()); err != nil || v != a {
		t.Error("the live session ended:", err)
	}
	if ok, err := db.SetupCodeValid(t.Context(), a, code, time.Now()); !ok || err != nil {
		t.Error("the live code is gone:", err)
	}
}
