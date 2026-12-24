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
func wrongSessions(t *testing.T, db *Store, first, second history, vin Vehicle) map[string]string {
	t.Helper()
	now := time.Now()
	closed := openSession(t, db, first.v.Owner, now.Add(time.Hour))
	if err := db.SignOut(t.Context(), closed); err != nil {
		t.Fatal(err)
	}
	withoutOwner := first.v
	withoutOwner.Owner = ""
	return map[string]string{"signed out": closed, "ended": openSession(t, db, first.v.Owner, now),
		"of another account": session(t, db, second.v), "of the VIN": session(t, db, vin),
		"of the vehicle without its owner": session(t, db, withoutOwner), "that nobody has": "x", "without a token": ""}
}

func TestEveryWebWriteOfAnAccountNeedsItsSession(t *testing.T) {
	db := openDB(t, t.TempDir())
	vin, _ := vehicles(t)
	first, second := accountHistory(t, db, "first", vin), accountHistory(t, db, "second", vin)
	wrong := wrongSessions(t, db, first, second, vin)
	before, now := state(t, db.db.pool), time.Now()
	for how, token := range wrong {
		for name, write := range webWrites(t, db, first.v, now, first.report, first.entry, "") {
			if err := write(token); !errors.Is(err, ErrDenied) {
				t.Errorf("%s with a session %s: %v", name, how, err)
			}
		}
	}
	wantState(t, db.db.pool, before)
}

// The session ends while each write waits for the lock of its account. So a sign-out also waits for a running write.
func TestSessionThatEndsDuringTheWaitStopsEveryWrite(t *testing.T) {
	one, two := servers(t)
	vin, _ := vehicles(t)
	h := accountHistory(t, one, "first", vin)
	writes := webWrites(t, two, h.v, time.Now(), h.report, h.entry, "")
	data := func() []string {
		out := make([]string, 0, len(replacedTables))
		for _, table := range replacedTables {
			out = append(out, dump(t, one.db.pool, table)...)
		}
		return out
	}
	before := data()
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
	if !slices.Equal(data(), before) {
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
