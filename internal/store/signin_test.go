package store

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"
)

const otherLogin, passB = "other", "hash b"

// account adds a user and returns it with its hash, as the server reads them before the slow check.
func account(t *testing.T, db *Store, login, hash string) (Account, string) {
	t.Helper()
	err := db.exclusive(t.Context(), everything, func(tx *sql.Tx) error {
		return addAccount(t.Context(), tx, newReportID(), login, hash)
	})
	if err != nil {
		t.Fatal(err)
	}
	a, stored, err := db.AccountCredential(t.Context(), login)
	if err != nil || a.ID == "" || a.Login != login {
		t.Fatal(a, err)
	}
	return a, stored
}

func signIn(t *testing.T, db *Store, a Account, hash string, remember bool, now time.Time) string {
	t.Helper()
	token, err := db.SignIn(t.Context(), a, hash, remember, now)
	if err != nil {
		t.Fatal(err)
	}
	return token
}

// accountWrites has the methods that write for an account. CreateFirstAdmin writes only without an account, and
// TestFirstStartChecksAgainAfterItsWait covers its lock.
func accountWrites(t *testing.T, db *Store, now time.Time) map[string]func(string) error {
	t.Helper()
	a, hash := account(t, db, ownLogin, "hash")
	token := signIn(t, db, a, hash, false, now)
	return map[string]func(string) error{
		"SignIn": func(string) error {
			_, err := db.SignIn(t.Context(), a, hash, true, now)
			return err
		},
		"SignOut": func(string) error { return db.SignOut(t.Context(), token) },
	}
}

func TestSessionsEndAtTheirFixedTime(t *testing.T) {
	const slack = 10 * time.Second // the time continues during a slow test
	db := openDB(t, t.TempDir())
	a, hash := account(t, db, ownLogin, "hash")
	for remember, ttl := range map[bool]time.Duration{false: AccountTTL, true: RememberTTL} {
		start := time.Now()
		token := signIn(t, db, a, hash, remember, start)
		rows := lines(t, db.db, sessionRows)
		end, err := db.SessionEnd(t.Context(), token, start)
		if late := end.Sub(start.Truncate(time.Second).Add(ttl)); err != nil || late < 0 || late > slack {
			t.Errorf("remember %v: ends at %v, %v", remember, end, err)
		}
		for at, want := range map[time.Time]error{start: nil, end.Add(-slack): nil, end: sql.ErrNoRows,
			end.Add(time.Hour): sql.ErrNoRows} {
			got, err := db.SignedIn(t.Context(), token, at)
			if !errors.Is(err, want) || (err == nil && got != a) || (err != nil && got != Account{}) {
				t.Errorf("remember %v at %v: %v %v", remember, at, got, err)
			}
			if _, err = db.SessionEnd(t.Context(), token, at); !errors.Is(err, want) {
				t.Errorf("remember %v at %v: end %v", remember, at, err)
			}
		}
		if !slices.Equal(lines(t, db.db, sessionRows), rows) {
			t.Error("a check changed a session")
		}
	}
}

func TestSignInDeletesOnlyEndedSessions(t *testing.T) {
	db := openDB(t, t.TempDir())
	a, hash := account(t, db, ownLogin, "hash")
	b, _ := account(t, db, otherLogin, hash)
	now := time.Now()
	live := map[string]Account{}
	for _, who := range []Account{a, b} {
		live[signIn(t, db, who, hash, false, now)] = who
		live[signIn(t, db, who, hash, true, now)] = who
	}
	for i, who := range []Account{a, b, a, b} {
		put(t, db.db.pool, "INSERT INTO account_sessions VALUES(?,?,?)", string(rune('a'+i)), who.ID, now.Unix()-int64(i))
	}
	v, _ := vehicles(t)
	vin := session(t, db, v)
	live[signIn(t, db, a, hash, false, now)] = a
	if n := rowCount(t, db, "account_sessions"); n != len(live) {
		t.Error(n, "sessions, want", len(live))
	}
	for token, who := range live {
		if got, err := db.SignedIn(t.Context(), token, now); err != nil || got != who {
			t.Error(got, err)
		}
	}
	if _, err := db.Lookup(t.Context(), vin, now); err != nil {
		t.Error("the session of a vehicle ended", err)
	}
}

// All three must cost the same work and have the same answer, or a sign-in tells whether a login exists.
func TestLoginWithoutAPasswordIsLikeAWrongPassword(t *testing.T) {
	db := openDB(t, t.TempDir())
	account(t, db, ownLogin, HashPassword(ownPass))
	account(t, db, otherLogin, "")
	// The version and the parameters of Argon2id, and the length of the salt and the key.
	work := func(hash string) []string {
		parts := strings.Split(hash, "$")
		return append(parts[:4:4], strings.Repeat("x", len(parts[4])), strings.Repeat("x", len(parts[5])))
	}
	want := work(HashPassword("x"))
	for _, login := range []string{ownLogin, otherLogin, "nobody"} {
		a, hash, err := db.AccountCredential(t.Context(), login)
		if err != nil || !slices.Equal(work(hash), want) {
			t.Error(login, "has other work", err)
		}
		for _, password := range []string{"", defaultPassword, "wrong passphrase 2"} {
			if VerifyPassword(hash, password) {
				t.Errorf("%s: accepted %q", login, password)
			}
		}
		if login == ownLogin {
			hash = "a hash from before a change"
		}
		for _, hash := range []string{hash, ""} {
			if token, err := db.SignIn(t.Context(), a, hash, false, time.Now()); token != "" || !errors.Is(err, ErrDenied) {
				t.Errorf("%s with %q: %v", login, hash, err)
			}
		}
	}
	if n := rowCount(t, db, "account_sessions"); n != 0 {
		t.Error(n, "sessions")
	}
}

// grants describes all rows that give access.
func grants(t *testing.T, db *Store) string {
	t.Helper()
	const codes = "SELECT account||' '||digest||' '||expires FROM account_codes ORDER BY account"
	rows := slices.Concat(lines(t, db.db, accountRows), lines(t, db.db, codes), lines(t, db.db, sessionRows))
	return strings.Join(rows, "\n")
}

const (
	renamed    = "renamed"
	ofOwnLogin = " WHERE login='" + ownLogin + "'"
	rename     = "UPDATE accounts SET login='" + renamed + "'" + ofOwnLogin
	takeLogin  = "UPDATE accounts SET login='" + ownLogin + "' WHERE login='" + otherLogin + "'"
)

// Another process changes the account while the sign-in, after its slow check, waits for the lock.
func TestSignInChecksTheAccountAgain(t *testing.T) {
	for name, c := range map[string]struct {
		hashB   string
		changes []string
		login   string
	}{
		"other login":                         {passB, []string{rename}, renamed},
		"other login, and B gets the old one": {passB, []string{rename, takeLogin}, renamed},
		"the same, and B has an equal hash":   {"hash a", []string{rename, takeLogin}, renamed},
		"new password":                        {passB, []string{"UPDATE accounts SET hash='new'" + ofOwnLogin}, ownLogin},
		"new password that B already uses":    {"new", []string{"UPDATE accounts SET hash='new'" + ofOwnLogin}, ownLogin},
	} {
		t.Run(name, func(t *testing.T) {
			ctx, now := t.Context(), time.Now()
			one, two := servers(t)
			a, hash := account(t, one, ownLogin, "hash a")
			b, _ := account(t, one, otherLogin, c.hashB)
			earlier := signIn(t, one, a, hash, true, now)
			signIn(t, one, b, c.hashB, false, now)
			for _, who := range []Account{a, b} {
				put(t, one.db.pool, "INSERT INTO account_codes VALUES(?,?,?)", who.ID, digest(who.Login), now.Unix()+100)
			}
			// It has ended. A refused sign-in does not delete it either.
			put(t, one.db.pool, "INSERT INTO account_sessions VALUES('ended',?,1)", b.ID)
			refusedDuring(t, one, two, a, hash, c.changes)
			if got, err := one.SignedIn(ctx, earlier, now); err != nil || got.ID != a.ID || got.Login != c.login {
				t.Error("the earlier session of A:", got, err)
			}
			again, hash, err := one.AccountCredential(ctx, c.login)
			if err != nil || again.ID != a.ID {
				t.Fatal(again, err)
			}
			got, err := one.SignedIn(ctx, signIn(t, one, again, hash, false, now), now)
			if err != nil || got != again {
				t.Error("the present credentials do not work", got, err)
			}
		})
	}
}

// refusedDuring applies the changes while a sign-in waits. Nothing else may change.
func refusedDuring(t *testing.T, one, two *Store, a Account, hash string, changes []string) {
	t.Helper()
	ctx, done := t.Context(), make(chan error, 1)
	try := func() error {
		token, err := two.SignIn(ctx, a, hash, false, time.Now())
		if token != "" {
			t.Error("a refused sign-in has a token")
		}
		return err
	}
	before := lines(t, one.db, sessionRows)
	err := one.exclusive(ctx, a.ID, func(tx *sql.Tx) error {
		go func() { done <- try() }()
		time.Sleep(100 * time.Millisecond)
		for _, change := range changes {
			if _, err := tx.ExecContext(ctx, change); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Error(err)
	}
	if err = <-done; !errors.Is(err, ErrDenied) {
		t.Error("not refused:", err)
	}
	if !slices.Equal(lines(t, one.db, sessionRows), before) {
		t.Error("the refused sign-in changed a session")
	}
	changed := grants(t, one)
	if err = try(); !errors.Is(err, ErrDenied) || grants(t, one) != changed {
		t.Error("another try changed something", err)
	}
}

func TestSignOutEndsOneSession(t *testing.T) {
	db := openDB(t, t.TempDir())
	now := time.Now()
	a, hash := account(t, db, ownLogin, "hash")
	closed, other := signIn(t, db, a, hash, true, now), signIn(t, db, a, hash, false, now)
	for _, token := range []string{closed, closed, "nothing", ""} {
		if err := db.SignOut(t.Context(), token); err != nil {
			t.Error(err)
		}
	}
	if _, err := db.SignedIn(t.Context(), closed, now); !errors.Is(err, sql.ErrNoRows) {
		t.Error("the closed session is open", err)
	}
	if _, err := db.SessionEnd(t.Context(), closed, now); !errors.Is(err, sql.ErrNoRows) {
		t.Error("the closed session has an end", err)
	}
	if _, err := db.SignedIn(t.Context(), other, now); err != nil {
		t.Error("the other session ended", err)
	}
}

func TestSessionOfOneKindIsNoneOfTheOther(t *testing.T) {
	db := openDB(t, t.TempDir())
	now := time.Now()
	a, hash := account(t, db, ownLogin, "hash")
	v, _ := vehicles(t)
	person, vin := signIn(t, db, a, hash, false, now), session(t, db, v)
	if _, err := db.Lookup(t.Context(), person, now); !errors.Is(err, sql.ErrNoRows) {
		t.Error("an account session opens a vehicle", err)
	}
	if _, err := db.SignedIn(t.Context(), vin, now); !errors.Is(err, sql.ErrNoRows) {
		t.Error("a vehicle session opens an account", err)
	}
	if _, err := db.AddTest(t.Context(), person, v, now, workshop("2026-05-01")); !errors.Is(err, ErrDenied) {
		t.Error("an account session writes to a VIN history", err)
	}
	if err := errors.Join(db.SignOut(t.Context(), vin), db.Lock(t.Context(), person)); err != nil {
		t.Error(err)
	}
	_, err := db.Lookup(t.Context(), vin, now)
	_, other := db.SignedIn(t.Context(), person, now)
	if err = errors.Join(err, other); err != nil {
		t.Error("the end of one kind ended the other", err)
	}
}

func TestSignInUsesTheTimeAfterItsWait(t *testing.T) {
	one, two := servers(t)
	a, hash := account(t, one, ownLogin, "hash")
	now := time.Now()
	put(t, one.db.pool, "INSERT INTO account_sessions VALUES('soon',?,?)", a.ID, now.Unix()+1)
	token := ""
	hold(t, one, func() {
		var err error
		if token, err = two.SignIn(context.WithoutCancel(t.Context()), a, hash, false, now); err != nil {
			t.Error(err)
		}
	})
	if end, err := two.SessionEnd(t.Context(), token, now); err != nil || end.Unix() < now.Add(AccountTTL).Unix()+2 {
		t.Error("the session is shorter than its time", end, err)
	}
	if n := rowCount(t, one, "account_sessions"); n != 1 {
		t.Error("the session that ended during the wait is still there")
	}
}

func addEnded(t *testing.T, db *Store, who Account, rows int) {
	t.Helper()
	const query = "INSERT INTO account_sessions SELECT md5(random()::text||n),?,1 FROM generate_series(1,?::int) n"
	put(t, db.db.pool, query, who.ID, rows)
}

// Each clean-up can find the rows in another order. SQLite has one writer.
func TestSimultaneousSignInsWithManyEndedSessions(t *testing.T) {
	dir := t.TempDir()
	postgresOnly(t, dir)
	db := openDB(t, dir)
	accounts, tokens := make([]Account, 8), make([]string, 8)
	for i := range accounts {
		accounts[i], _ = account(t, db, otherLogin+string(rune('a'+i)), passB)
	}
	v, _ := vehicles(t)
	vin, now := session(t, db, v), time.Now()
	kept := signIn(t, db, accounts[0], passB, true, now)
	for range rounds {
		tasks := make([]func(), 0, 2*len(accounts))
		for i, who := range accounts {
			addEnded(t, db, who, 500)
			closed := tokens[i]
			tasks = append(tasks, func() {
				var err error
				if tokens[i], err = db.SignIn(t.Context(), who, passB, false, time.Now()); err != nil {
					t.Error("sign-in:", err)
				}
			}, func() {
				if err := db.SignOut(t.Context(), closed); err != nil {
					t.Error("sign-out:", err)
				}
			})
		}
		together(tasks...)
	}
	live := slices.Concat(tokens, []string{kept, signIn(t, db, accounts[1], passB, false, now)})
	for _, token := range live {
		if _, err := db.SignedIn(t.Context(), token, now); err != nil {
			t.Error("a live session ended:", err)
		}
	}
	if n := rowCount(t, db, "account_sessions"); n != len(live) {
		t.Error(n, "sessions, want", len(live))
	}
	if _, err := db.Lookup(t.Context(), vin, now); err != nil || rowCount(t, db, "sessions") != 1 {
		t.Error("the session of a vehicle changed:", err)
	}
}

// The clean-up concerns all accounts, but a slow transaction of one account must not stop the sign-in of the others.
func TestSignInDoesNotWaitForAnotherAccount(t *testing.T) {
	dir := t.TempDir()
	postgresOnly(t, dir)
	db := openDB(t, dir)
	a, hash := account(t, db, ownLogin, "hash")
	b, _ := account(t, db, otherLogin, passB)
	addEnded(t, db, b, 3)
	err := db.exclusive(t.Context(), b.ID, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(t.Context(), "DELETE FROM account_sessions WHERE account=?", b.ID); err != nil {
			return err
		}
		ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
		defer cancel()
		_, err := db.SignIn(ctx, a, hash, false, time.Now())
		return err
	})
	if err != nil {
		t.Error("the sign-in waited:", err)
	}
	if n := rowCount(t, db, "account_sessions"); n != 1 {
		t.Error(n, "sessions, want 1")
	}
}

// A read can wait for a connection. SQLite has only one.
func TestAccountSessionThatEndsBeforeItsLookupIsRefused(t *testing.T) {
	sqliteOnly(t)
	db := openDB(t, t.TempDir())
	a, hash := account(t, db, ownLogin, "hash")
	token := signIn(t, db, a, hash, true, time.Now().Add(2*time.Second-RememberTTL))
	now := time.Now()
	hold(t, db, func() {
		if got, err := db.SignedIn(t.Context(), token, now); !errors.Is(err, sql.ErrNoRows) || got != (Account{}) {
			t.Error("found an ended session", err)
		}
	}, func() {
		if _, err := db.SessionEnd(t.Context(), token, now); !errors.Is(err, sql.ErrNoRows) {
			t.Error("an ended session has an end", err)
		}
	})
}
