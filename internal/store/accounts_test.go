package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
)

const (
	ownLogin = "synthetic.owner"
	ownPass  = "synthetic passphrase 1"
	// accountRows and sessionRows give one text for each row.
	accountRows = "SELECT id||' '||login||' '||role||' '||hash||' '||last_vehicle FROM accounts ORDER BY id"
	sessionRows = "SELECT digest||' '||account||' '||expires FROM account_sessions ORDER BY digest"
)

// opens reports whether the login and the password give a session.
func opens(t *testing.T, db *Store, login, password string) bool {
	t.Helper()
	a, hash, err := db.AccountCredential(t.Context(), login)
	if err != nil {
		t.Fatal(err)
	}
	if !VerifyPassword(hash, password) {
		return false
	}
	token, err := db.SignIn(t.Context(), a, hash, false, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	got, err := db.SignedIn(t.Context(), token, time.Now())
	if err != nil || got != a {
		t.Error(got, "want", a, err)
	}
	return true
}

func firstAdmin(t *testing.T, db *Store, login, password string) {
	t.Helper()
	if err := db.CreateFirstAdmin(t.Context(), login, password, time.Now()); err != nil {
		t.Fatal(err)
	}
}

func addAccount(ctx context.Context, tx *sql.Tx, id, login, hash string) error {
	_, err := tx.ExecContext(ctx, "INSERT INTO accounts VALUES(?,?,'user',?,0,1)", id, login, hash)
	return err
}

func TestLoginFor(t *testing.T) {
	longest := strings.Repeat("x", 32)
	for input, want := range map[string]string{"abc": "abc", "A.b_C-9": "a.b_c-9", longest: longest, "": "", "ab": "",
		longest + "x": "", "a b": "", " abc": "", "abc\n": "", "äbc": "", "Kabc": ""} {
		if got, ok := LoginFor(input); got != want || ok != (want != "") {
			t.Errorf("%q: %q %v", input, got, ok)
		}
	}
}

func TestOnlyTheChosenCredentialsOfTheFirstAdminWork(t *testing.T) {
	for name, c := range map[string]struct{ login, password, stored, works string }{
		"default": {"", "", defaultLogin, defaultPassword},
		"chosen":  {"Synthetic.Owner", ownPass, ownLogin, ownPass},
	} {
		t.Run(name, func(t *testing.T) {
			db := openDB(t, t.TempDir())
			firstAdmin(t, db, c.login, c.password)
			a, _, err := db.AccountCredential(t.Context(), c.stored)
			if err != nil || a.Role != RoleAdmin || a.Login != c.stored {
				t.Fatal(a, err)
			}
			wantUUIDv7(t, a.ID)
			for _, login := range []string{defaultLogin, ownLogin} {
				for _, password := range []string{defaultPassword, ownPass, ""} {
					want := login == c.stored && password == c.works
					if got := opens(t, db, login, password); got != want {
						t.Errorf("%q with %q opens a session: %v", login, password, got)
					}
				}
			}
		})
	}
}

func TestLaterStartsIgnoreTheCredentials(t *testing.T) {
	db := openDB(t, t.TempDir())
	firstAdmin(t, db, ownLogin, ownPass)
	before := lines(t, db.db, accountRows)
	for _, c := range [][2]string{{"", ""}, {ownLogin, "another passphrase 2"}, {"later", ownPass}, {"!", ""}, {"", "x"}} {
		firstAdmin(t, db, c[0], c[1])
	}
	if got := lines(t, db.db, accountRows); len(got) != 1 || !slices.Equal(got, before) {
		t.Error(got, "want", before)
	}
}

// The default password is too short, so it works only as the default and never as a chosen password.
func TestInvalidCredentialsCreateNoAdmin(t *testing.T) {
	db := openDB(t, t.TempDir())
	for _, c := range [][2]string{{ownLogin, ""}, {"", ownPass}, {"no login!", ownPass}, {ownLogin, "short-pass1"},
		{ownLogin, strings.Repeat("ü", MaxPassword+1)}, {defaultLogin, defaultPassword}, {"", defaultPassword}} {
		err := db.CreateFirstAdmin(t.Context(), c[0], c[1], time.Now())
		if !errors.Is(err, ErrFirstAdmin) {
			t.Fatalf("%q: %v", c, err)
		}
		for _, value := range c {
			if value != "" && strings.Contains(err.Error(), value) {
				t.Errorf("the message contains %q", value)
			}
		}
	}
	if n := rowCount(t, db, "accounts"); n != 0 {
		t.Error(n, "accounts")
	}
	firstAdmin(t, db, ownLogin, strings.Repeat("ü", MaxPassword))
}

func TestSimultaneousFirstStartsCreateOneAdmin(t *testing.T) {
	one, two := servers(t)
	const starts = 6
	tasks := make([]func(), 0, starts)
	credentials := func(i int) (string, string) {
		return fmt.Sprintf("start-%d", i), fmt.Sprintf("synthetic passphrase %d", i)
	}
	for i := range starts {
		tasks = append(tasks, func() {
			login, password := credentials(i)
			if err := []*Store{one, two}[i%2].CreateFirstAdmin(t.Context(), login, password, time.Now()); err != nil {
				t.Error(err)
			}
		})
	}
	together(tasks...)
	if n := rowCount(t, one, "accounts"); n != 1 {
		t.Fatal(n, "admins")
	}
	works := 0
	for i := range starts {
		if login, password := credentials(i); opens(t, one, login, password) {
			works++
		}
	}
	if works != 1 {
		t.Error(works, "logins work")
	}
}

// The other process has found no account and waits for the lock when this one creates the admin.
func TestFirstStartChecksAgainAfterItsWait(t *testing.T) {
	one, two := servers(t)
	done := make(chan error, 1)
	err := one.exclusive(t.Context(), everything, func(tx *sql.Tx) error {
		go func() { done <- two.CreateFirstAdmin(t.Context(), "second", ownPass, time.Now()) }()
		select {
		case err := <-done:
			t.Error("did not wait", err)
			done <- err
		case <-time.After(500 * time.Millisecond):
		}
		return addAccount(t.Context(), tx, newReportID(), "first", "hash")
	})
	if err = errors.Join(err, <-done); err != nil {
		t.Fatal(err)
	}
	if got := lines(t, one.db, "SELECT login FROM accounts"); !slices.Equal(got, []string{"first"}) {
		t.Error(got)
	}
}

func TestInterruptedFirstStartLeavesNoAdmin(t *testing.T) {
	db := openDB(t, t.TempDir())
	ctx, cancel := context.WithCancel(t.Context())
	EndBeforeCommit(t, cancel)
	if err := db.CreateFirstAdmin(ctx, "", "", time.Now()); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if n := rowCount(t, db, "accounts"); n != 0 {
		t.Fatal(n, "accounts")
	}
	beforeCommit = func(*sql.Tx) {}
	firstAdmin(t, db, ownLogin, ownPass)
	if !opens(t, db, ownLogin, ownPass) || opens(t, db, defaultLogin, defaultPassword) {
		t.Error("the next start did not create its own admin")
	}
}

func TestDefaultPasswordWarning(t *testing.T) {
	db := openDB(t, t.TempDir())
	warning := func() string {
		t.Helper()
		text, err := db.DefaultPasswordWarning(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		return text
	}
	if text := warning(); text != "" {
		t.Error("a warning without an account:", text)
	}
	firstAdmin(t, db, "", "")
	_, hash, err := db.AccountCredential(t.Context(), defaultLogin)
	if err != nil {
		t.Fatal(err)
	}
	for _, login := range []string{defaultLogin, ownLogin} {
		put(t, db.db.pool, "UPDATE accounts SET login=?", login)
		text := warning()
		if text == "" {
			t.Error("no warning for", login)
		}
		for _, secret := range []string{login, hash, defaultPassword} {
			if strings.Contains(text, secret) {
				t.Errorf("%q contains %q", text, secret)
			}
		}
	}
	for _, change := range []string{"role='user'", "role='admin',hash=''"} {
		put(t, db.db.pool, "UPDATE accounts SET "+change)
		if text := warning(); text != "" {
			t.Error("a warning after", change)
		}
	}
	put(t, db.db.pool, "UPDATE accounts SET hash=?", HashPassword(ownPass))
	if text := warning(); text != "" {
		t.Error("a warning after a new password")
	}
}
