package store

import (
	"database/sql"
	"errors"
	"slices"
	"testing"
	"time"
)

// openSession opens a session without a sign-in, because the accounts of these tests have no password.
func openSession(t *testing.T, db *Store, account string, end time.Time) string {
	t.Helper()
	token := randomID()
	put(t, db.db.pool, "INSERT INTO account_sessions VALUES(?,?,?)", digest(token), account, end.Unix())
	return token
}

// wrongSessions returns tokens that must not write for first. second is another account with the same VIN.
func wrongSessions(t *testing.T, db *Store, first, second history) map[string]string {
	t.Helper()
	now := time.Now()
	closed := openSession(t, db, first.v.Owner, now.Add(time.Hour))
	if err := db.SignOut(t.Context(), closed); err != nil {
		t.Fatal(err)
	}
	return map[string]string{"signed out": closed, "past its end": openSession(t, db, first.v.Owner, now),
		"of another account": session(t, db, second.v), "that nobody has": "x", "without a token": ""}
}

// accountVehicleWrites has every method that writes for a web request of an account on its vehicles.
func accountVehicleWrites(t *testing.T, db *Store, h history, now time.Time) map[string]func(token string) error {
	t.Helper()
	out := webWrites(t, db, h.v, now, h.report, h.entry)
	out["NameVehicle"] = func(token string) error { return db.NameVehicle(t.Context(), token, h.v, now, familyCar) }
	out["RemoveReport"] = func(token string) error { return db.RemoveReport(t.Context(), token, h.v, now, h.report) }
	out["RemoveVehicle"] = func(token string) error { return db.RemoveVehicle(t.Context(), token, h.v, now) }
	out["AddVehicle"] = func(token string) error {
		_, car := vehicles(t)
		_, err := db.AddVehicle(t.Context(), token, h.v.Owner, car, now)
		return err
	}
	return out
}

func TestEveryWebWriteOfAnAccountNeedsItsSession(t *testing.T) {
	db := openDB(t, t.TempDir())
	vin, _ := vehicles(t)
	first, second := accountHistory(t, db, "first", vin), accountHistory(t, db, "second", vin)
	wrong := wrongSessions(t, db, first, second)
	taken, own, old := second.v, session(t, db, first.v), vinHistory(t, db, vin)
	taken.Owner = first.v.Owner
	before, now := state(t, db.db.pool), time.Now()
	for how, token := range wrong {
		for name, write := range accountVehicleWrites(t, db, first, now) {
			if err := write(token); !errors.Is(err, ErrDenied) {
				t.Errorf("%s with a session %s: %v", name, how, err)
			}
		}
	}
	for name, write := range webWrites(t, db, taken, now, second.report, second.entry) {
		if err := write(own); !errors.Is(err, ErrDenied) {
			t.Errorf("%s with the vehicle of another account: %v", name, err)
		}
	}
	for name, write := range webWrites(t, db, old.v, now, old.report, old.entry) {
		for _, token := range []string{own, ""} {
			if err := write(token); !errors.Is(err, ErrDenied) {
				t.Errorf("%s in a VIN history: %v", name, err)
			}
		}
	}
	wantState(t, db.db.pool, before)
}

// ownedRows returns the accounts and all rows with an owner.
func ownedRows(t *testing.T, db *Store) []string {
	t.Helper()
	out := make([]string, 0, len(replacedTables)+2)
	for _, table := range append([]string{accountTable, "vehicles"}, replacedTables...) {
		out = append(out, dump(t, db.db.pool, table)...)
	}
	return out
}

// The session ends while each write waits for the lock of its account. So a sign-out also waits for a running write.
func TestSessionThatEndsDuringTheWaitStopsEveryWrite(t *testing.T) {
	one, two := servers(t)
	vin, _ := vehicles(t)
	h := accountHistory(t, one, "first", vin)
	writes := accountVehicleWrites(t, two, h, time.Now())
	before := ownedRows(t, one)
	for name, write := range writes {
		token, done := session(t, one, h.v), make(chan error, 1)
		err := one.exclusive(t.Context(), h.v.Owner, func(tx *sql.Tx) error {
			go func() { done <- write(token) }()
			time.Sleep(50 * time.Millisecond)
			_, err := tx.ExecContext(t.Context(), "DELETE FROM account_sessions WHERE digest=?", digest(token))
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
		if err = <-done; !errors.Is(err, ErrDenied) {
			t.Errorf("%s did not wait for the end of its session: %v", name, err)
		}
	}
	if !slices.Equal(ownedRows(t, one), before) {
		t.Error("a refused write changed something")
	}
}

// The operator has no session. The writes wait for the account too.
func TestOperatorWaitsForTheAccount(t *testing.T) {
	one, two := servers(t)
	vin, _ := vehicles(t)
	h := accountHistory(t, one, "first", vin)
	for name, write := range operatorWrites(t, two, h.v, time.Now(), h.report) {
		done := make(chan struct{})
		err := one.exclusive(t.Context(), h.v.Owner, func(*sql.Tx) error {
			go func() {
				defer close(done)
				_ = write("")
			}()
			select {
			case <-done:
				t.Error(name, "did not wait")
			case <-time.After(50 * time.Millisecond):
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		<-done
	}
}
