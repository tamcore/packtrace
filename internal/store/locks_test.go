package store

import (
	"database/sql"
	"errors"
	"maps"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/tamcore/packtrace/internal/battery"
)

// allWrites has every method that writes, for web requests and for the operator.
func allWrites(t *testing.T, db *Store, v Vehicle) map[string]func(token string) error {
	t.Helper()
	ctx, now := t.Context(), time.Now()
	report, entry := seed(t, db, v, now), enter(t, db, v, workshop("2026-05-01"))
	out := webWrites(t, db, v, now, report, entry)
	maps.Copy(out, accountWrites(t, db, now))
	maps.Copy(out, accountChanges(t, db, now))
	maps.Copy(out, vehicleWrites(t, db, now))
	maps.Copy(out, passkeyWrites(t, db, now))
	maps.Copy(out, adminWrites(t, db, now))
	maps.Copy(out, map[string]func(string) error{
		"Expire": func(string) error {
			_, _, err := db.Expire(ctx, now, true)
			return err
		},
	})
	maps.Copy(out, operatorWrites(t, db, v, now, report))
	return out
}

// operatorWrites has every method that writes the data of one vehicle without a session.
func operatorWrites(t *testing.T, db *Store, v Vehicle, now time.Time, report string) map[string]func(string) error {
	ctx := t.Context()
	remove := func(scope Scope) func(string) error {
		return func(string) error {
			_, err := db.Remove(ctx, v, report, scope, true)
			return err
		}
	}
	return map[string]func(string) error{
		"Remove":            remove(ScopeReport),
		"Remove the inputs": remove(ScopeSources),
		"RemoveTests": func(string) error {
			_, err := db.RemoveTests(ctx, v, true)
			return err
		},
		"RemovePreference": func(string) error {
			_, err := db.RemovePreference(ctx, v)
			return err
		},
		"Save": func(string) error {
			_, err := db.Save(ctx, v, now, battery.Report{}, assumed(t), rawPair(), "")
			return err
		},
	}
}

// A copy or an upgrade in another process holds this lock.
func TestEveryWriteWaitsForTheSchemaLock(t *testing.T) {
	one, two := servers(t)
	a, _ := cars(t, one)
	for name, write := range allWrites(t, two, a) {
		t.Run(name, func(t *testing.T) {
			token := session(t, two, a)
			done := make(chan struct{})
			err := one.exclusive(t.Context(), everything, func(*sql.Tx) error {
				go func() {
					defer close(done)
					_ = write(token)
				}()
				select {
				case <-done:
					t.Error("did not wait")
				case <-time.After(100 * time.Millisecond):
				}
				return nil
			})
			if err != nil {
				t.Error(err)
			}
			<-done
		})
	}
}

// hold blocks all writes for longer than the two seconds that a grant in these tests lasts.
func hold(t *testing.T, db *Store, tasks ...func()) {
	t.Helper()
	var wg sync.WaitGroup
	err := db.exclusive(t.Context(), everything, func(*sql.Tx) error {
		for _, f := range tasks {
			wg.Go(f)
		}
		time.Sleep(2100 * time.Millisecond)
		return nil
	})
	if err != nil {
		t.Error(err)
	}
	wg.Wait()
}

// grantAccount runs a statement for an account of the target, which gets one if it has none.
func grantAccount(statement string) func(*Store, Vehicle) error {
	return func(db *Store, _ Vehicle) error {
		_, err := db.db.pool.Exec(`INSERT INTO accounts SELECT ?,'extra','user','',0,1
WHERE NOT EXISTS (SELECT 1 FROM accounts)`, newReportID())
		if err == nil {
			_, err = db.db.pool.Exec(statement)
		}
		return err
	}
}

// A session or a code from before the move could open the copied reports.
func TestCopyRefusesATargetThatGrantsAccess(t *testing.T) {
	for table, grant := range map[string]func(*Store, Vehicle) error{
		"account_sessions": grantAccount("INSERT INTO account_sessions SELECT 'x',id,1 FROM accounts LIMIT 1"),
		"account_codes":    grantAccount("INSERT INTO account_codes SELECT id,'x',1 FROM accounts LIMIT 1"),
	} {
		t.Run(table, func(t *testing.T) {
			ctx, dir := t.Context(), t.TempDir()
			dsn := postgresOnly(t, dir)
			fullData(t, dir) // vehicle a has a password
			before, target := fileSum(t, dir), openDB(t, dir)
			a, b := vehicles(t)
			if err := grant(target, a); err != nil {
				t.Fatal(err)
			}
			rows := "SELECT g::text FROM " + table + " g"
			refused := func(reports int) {
				t.Helper()
				granted := lines(t, target.db, rows)
				for _, apply := range []bool{false, true} {
					if _, err := CopyToPostgres(ctx, dir, dsn, apply); !errors.Is(err, ErrConflict) {
						t.Error("no conflict", apply, err)
					}
				}
				if !slices.Equal(lines(t, target.db, rows), granted) || len(granted) != 1 ||
					rowCount(t, target, "reports") != reports || fileSum(t, dir) != before {
					t.Error("the refused copy changed something")
				}
			}
			refused(0)
			clearTable(t, target, table)
			put(t, target.db.pool, "DELETE FROM accounts WHERE login='extra'")
			if _, err := CopyToPostgres(ctx, dir, dsn, true); err != nil {
				t.Fatal(err)
			}
			if err := grant(target, b); err != nil {
				t.Fatal(err)
			}
			refused(5)
		})
	}
}

func clearTable(t *testing.T, db *Store, table string) {
	t.Helper()
	if _, err := execute(t, db, "TRUNCATE "+table); err != nil {
		t.Fatal(err)
	}
}
