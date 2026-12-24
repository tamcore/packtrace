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
	out := webWrites(t, db, v, now, report, entry, "")
	maps.Copy(out, accountWrites(t, db, now))
	maps.Copy(out, accountChanges(t, db, now))
	maps.Copy(out, vehicleWrites(t, db, now))
	maps.Copy(out, adminWrites(t, db, now))
	maps.Copy(out, map[string]func(string) error{
		"Lock": func(token string) error { return db.Lock(ctx, token) },
		"Unlock": func(string) error {
			_, err := db.Unlock(ctx, v, "", now)
			return err
		},
		"IssueSetupCode": func(string) error {
			_, err := db.IssueSetupCode(ctx, v, now)
			return err
		},
		"Enroll": func(string) error {
			_, err := db.Enroll(ctx, v, "unknown", "hash", now)
			return err
		},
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
	a, _ := vehicles(t)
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

func TestAccessThatEndsDuringTheWaitIsRefused(t *testing.T) {
	ctx := t.Context()
	one, two := servers(t)
	a, b := vehicles(t)
	soon := time.Now().Add(2 * time.Second)
	code, err := two.IssueSetupCode(ctx, b, soon.Add(-SetupTTL))
	if err != nil {
		t.Fatal(err)
	}
	token, err := two.Unlock(ctx, a, "", soon.Add(-TTL))
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	hold(t, one, func() {
		if _, err := two.AddTest(ctx, token, a, now, workshop("2026-05-01")); !errors.Is(err, ErrDenied) {
			t.Error("wrote after the end of the session", err)
		}
	}, func() {
		if _, err := two.Enroll(ctx, b, code, "hash", now); !errors.Is(err, ErrDenied) {
			t.Error("used an expired setup code", err)
		}
	})
	if n, err := one.RemoveTests(ctx, a, false); err != nil || n != 0 {
		t.Error(n, err)
	}
}

// A read can wait for a connection. SQLite has only one.
func TestSessionThatEndsBeforeItsLookupIsRefused(t *testing.T) {
	sqliteOnly(t)
	db := openDB(t, t.TempDir())
	a, _ := vehicles(t)
	token, err := db.Unlock(t.Context(), a, "", time.Now().Add(2*time.Second-TTL))
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	hold(t, db, func() {
		if _, err := db.Lookup(t.Context(), token, now); !errors.Is(err, sql.ErrNoRows) {
			t.Error("found an ended session", err)
		}
	}, func() {
		if _, err := db.SessionEnd(t.Context(), token, now); !errors.Is(err, sql.ErrNoRows) {
			t.Error("an ended session has an end", err)
		}
	})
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

// A session or a code from before the move would open the copied history without its password.
func TestCopyRefusesATargetThatGrantsAccess(t *testing.T) {
	for table, grant := range map[string]func(*Store, Vehicle) error{
		"sessions": func(db *Store, v Vehicle) error {
			_, err := db.Unlock(t.Context(), v, "", time.Now())
			return err
		},
		"setup_codes": func(db *Store, v Vehicle) error {
			_, err := db.IssueSetupCode(t.Context(), v, time.Now())
			return err
		},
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
