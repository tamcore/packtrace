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

const (
	adminLogin = "operator"
	oldHash    = "old hash"
	newHash    = "new hash"
	useCode    = "UseAccountCode"
	addMethod  = "AddAccount"
)

// person is an account with a live session.
type person struct {
	Account
	token string
}

// join adds an account with oldHash and opens a session.
func join(t *testing.T, db *Store, login, role string) person {
	t.Helper()
	a, _ := account(t, db, login, oldHash)
	put(t, db.db.pool, "UPDATE accounts SET role=? WHERE id=?", role, a.ID)
	a.Role = role
	return person{a, signIn(t, db, a, oldHash, true, time.Now())}
}

// acting has the hash that join stores.
func (p person) acting() Acting { return Acting{p.token, oldHash} }

func codeFor(t *testing.T, db *Store, admin person, id string) string {
	t.Helper()
	code, err := db.IssueAccountCode(t.Context(), admin.acting(), id, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	return code
}

// access has all rows that give access, also from inside a transaction.
func access(t *testing.T, q querier) []string {
	t.Helper()
	const codes = "SELECT account||' '||digest||' '||expires FROM account_codes ORDER BY account"
	return slices.Concat(lines(t, q, accountRows), lines(t, q, codes), lines(t, q, sessionRows))
}

func wantAccessRows(t *testing.T, db *Store, want []string) {
	t.Helper()
	if got := access(t, db.db); !slices.Equal(got, want) {
		t.Errorf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// wantSession checks that token is the only session of the account and lasts 12 hours.
func wantSession(t *testing.T, db *Store, a Account, token string) {
	t.Helper()
	now := time.Now()
	if got, err := db.SignedIn(t.Context(), token, now); err != nil || got != a {
		t.Error("the new session:", got, err)
	}
	end, err := db.SessionEnd(t.Context(), token, now)
	if left := end.Sub(now); err != nil || left > AccountTTL || left < AccountTTL-time.Minute {
		t.Error("the new session lasts", left, err)
	}
	if got := lines(t, db.db, "SELECT digest FROM account_sessions WHERE account='"+a.ID+"'"); len(got) != 1 {
		t.Error(len(got), "sessions")
	}
}

func hashOf(t *testing.T, db *Store, a Account) string {
	t.Helper()
	hash, err := db.AccountHash(t.Context(), a)
	if err != nil {
		t.Fatal(err)
	}
	return hash
}

func TestNewCodeReplacesTheOldOneAndWorksOnce(t *testing.T) {
	ctx, now := t.Context(), time.Now()
	db := openDB(t, t.TempDir())
	admin, a := join(t, db, adminLogin, RoleAdmin), join(t, db, ownLogin, RoleUser)
	first := codeFor(t, db, admin, a.ID)
	code := codeFor(t, db, admin, a.ID)
	if got, err := db.SignedIn(ctx, a.token, now); err != nil || got != a.Account || hashOf(t, db, a.Account) != oldHash {
		t.Error("the code changed the password or a session", got, err)
	}
	before := access(t, db.db)
	refuse := func(name, code string) {
		t.Helper()
		if got, err := db.AccountForCode(ctx, a.Login, code, now); !errors.Is(err, ErrDenied) || got != (Account{}) {
			t.Errorf("%s: found %v %v", name, got, err)
		}
		if token, err := db.UseAccountCode(ctx, a.Account, code, newHash, now); !errors.Is(err, ErrDenied) || token != "" {
			t.Errorf("%s: used %v", name, err)
		}
	}
	refuse("replaced", first)
	refuse("wrong", newCode())
	refuse("empty", "")
	for _, at := range []time.Time{now.Add(SetupTTL + time.Minute), now.AddDate(1, 0, 0)} {
		if _, err := db.AccountForCode(ctx, a.Login, code, at); !errors.Is(err, ErrDenied) {
			t.Error("found a code after its end", err)
		}
	}
	wantAccessRows(t, db, before)

	typed := strings.ToLower(strings.ReplaceAll(code, "-", " "))
	if got, err := db.AccountForCode(ctx, a.Login, typed, now); err != nil || got != a.Account {
		t.Fatal(got, err)
	}
	token, err := db.UseAccountCode(ctx, a.Account, typed, newHash, now)
	if err != nil {
		t.Fatal(err)
	}
	wantSession(t, db, a.Account, token)
	if got := hashOf(t, db, a.Account); got != newHash {
		t.Error("hash", got)
	}
	if _, err = db.SignedIn(ctx, admin.token, now); err != nil {
		t.Error("the session of another account ended", err)
	}
	before = access(t, db.db)
	refuse("used", code)
	wantAccessRows(t, db, before)
}

// The answers must be equal, or a code tells whether a login exists.
func TestCodeOfAnotherAccountIsRefused(t *testing.T) {
	ctx, now := t.Context(), time.Now()
	db := openDB(t, t.TempDir())
	admin, a, b := join(t, db, adminLogin, RoleAdmin), join(t, db, ownLogin, RoleUser), join(t, db, otherLogin, RoleUser)
	code := codeFor(t, db, admin, a.ID)
	codeFor(t, db, admin, b.ID)
	before := access(t, db.db)
	for _, login := range []string{b.Login, admin.Login, "nobody", ""} {
		if _, err := db.AccountForCode(ctx, login, code, now); !errors.Is(err, ErrDenied) {
			t.Errorf("%q: %v", login, err)
		}
	}
	for _, who := range []Account{b.Account, admin.Account, {}, {ID: a.ID, Login: b.Login}, {ID: b.ID, Login: a.Login}} {
		if _, err := db.UseAccountCode(ctx, who, code, newHash, now); !errors.Is(err, ErrDenied) {
			t.Errorf("%v: %v", who, err)
		}
	}
	if _, err := db.UseAccountCode(ctx, a.Account, code, "", now); !errors.Is(err, ErrDenied) {
		t.Error("stored an empty hash", err)
	}
	wantAccessRows(t, db, before)
}

func TestInterruptedUseKeepsTheCode(t *testing.T) {
	db := openDB(t, t.TempDir())
	admin, a := join(t, db, adminLogin, RoleAdmin), join(t, db, ownLogin, RoleUser)
	code := codeFor(t, db, admin, a.ID)
	before := access(t, db.db)
	ctx, cancel := context.WithCancel(t.Context())
	EndBeforeCommit(t, cancel)
	if token, err := db.UseAccountCode(ctx, a.Account, code, newHash, time.Now()); err == nil || token != "" {
		t.Fatal("not interrupted")
	}
	wantAccessRows(t, db, before)
	beforeCommit = func(*sql.Tx) {}
	if _, err := db.UseAccountCode(t.Context(), a.Account, code, newHash, time.Now()); err != nil {
		t.Error("the code does not work any more", err)
	}
}

func TestPasswordChangeEndsTheCodeAndAllSessions(t *testing.T) {
	ctx, now := t.Context(), time.Now()
	db := openDB(t, t.TempDir())
	admin, a := join(t, db, adminLogin, RoleAdmin), join(t, db, ownLogin, RoleUser)
	signIn(t, db, a.Account, oldHash, false, now)
	code := codeFor(t, db, admin, a.ID)
	before := access(t, db.db)
	for name, c := range map[string]struct{ token, checked, hash string }{
		"wrong hash":               {a.token, "wrong", newHash},
		"no checked hash":          {a.token, "", newHash},
		"no new hash":              {a.token, oldHash, ""},
		"session of another":       {admin.token, oldHash, newHash},
		"unknown session":          {"x", oldHash, newHash},
		"hash for a missing check": {a.token, noPassword, newHash},
	} {
		token, err := db.SetAccountPassword(ctx, c.token, a.Account, c.checked, c.hash, now)
		if !errors.Is(err, ErrDenied) || token != "" {
			t.Errorf("%s: %v", name, err)
		}
	}
	wantAccessRows(t, db, before)
	token, err := db.SetAccountPassword(ctx, a.token, a.Account, oldHash, newHash, now)
	if err != nil {
		t.Fatal(err)
	}
	wantSession(t, db, a.Account, token)
	if _, err = db.AccountForCode(ctx, a.Login, code, now); !errors.Is(err, ErrDenied) {
		t.Error("the code still works", err)
	}
	if _, err = db.SignedIn(ctx, admin.token, now); err != nil {
		t.Error("the session of another account ended", err)
	}
}

func TestOwnLogin(t *testing.T) {
	ctx, now := t.Context(), time.Now()
	db := openDB(t, t.TempDir())
	admin, a, b := join(t, db, adminLogin, RoleAdmin), join(t, db, ownLogin, RoleUser), join(t, db, otherLogin, RoleUser)
	code := codeFor(t, db, admin, a.ID)
	before := access(t, db.db)
	for name, c := range map[string]struct {
		token, checked, login string
		want                  error
	}{
		"taken":              {a.token, oldHash, "OTHER", ErrLoginTaken},
		"form":               {a.token, oldHash, "no login!", ErrLogin},
		"wrong hash":         {a.token, "wrong", renamed, ErrDenied},
		"no checked hash":    {a.token, "", renamed, ErrDenied},
		"session of another": {b.token, oldHash, renamed, ErrDenied},
		"own login":          {a.token, oldHash, ownLogin, nil},
	} {
		if err := db.SetOwnLogin(ctx, c.token, a.Account, c.checked, c.login, now); !errors.Is(err, c.want) {
			t.Errorf("%s: %v", name, err)
		}
	}
	wantAccessRows(t, db, before)
	if err := db.SetOwnLogin(ctx, a.token, a.Account, oldHash, "Renamed", now); err != nil {
		t.Fatal(err)
	}
	a.Login = renamed
	if got, err := db.SignedIn(ctx, a.token, now); err != nil || got != a.Account {
		t.Error("the session ended or has the old login", got, err)
	}
	if got, err := db.AccountForCode(ctx, renamed, code, now); err != nil || got != a.Account {
		t.Error("the code ended", got, err)
	}
	if err := db.SetOwnLogin(ctx, b.token, b.Account, oldHash, ownLogin, now); err != nil {
		t.Error("the old login is not free", err)
	}
}

func TestSignOutEverywhereEndsAllSessionsOfOneAccount(t *testing.T) {
	ctx, now := t.Context(), time.Now()
	db := openDB(t, t.TempDir())
	admin, a := join(t, db, adminLogin, RoleAdmin), join(t, db, ownLogin, RoleUser)
	other := signIn(t, db, a.Account, oldHash, false, now)
	code := codeFor(t, db, admin, a.ID)
	if err := db.SignOutEverywhere(ctx, admin.token, a.Account, now); !errors.Is(err, ErrDenied) {
		t.Error("with the session of another account", err)
	}
	if err := db.SignOutEverywhere(ctx, a.token, a.Account, now); err != nil {
		t.Fatal(err)
	}
	for _, token := range []string{a.token, other} {
		if _, err := db.SignedIn(ctx, token, now); !errors.Is(err, sql.ErrNoRows) {
			t.Error("a session is open", err)
		}
	}
	signIn(t, db, a.Account, oldHash, false, now)
	before := access(t, db.db)
	if err := db.SignOutEverywhere(ctx, a.token, a.Account, now); !errors.Is(err, ErrDenied) {
		t.Error("with an ended session", err)
	}
	wantAccessRows(t, db, before)
	if _, err := db.SignedIn(ctx, admin.token, now); err != nil {
		t.Error("the session of another account ended", err)
	}
	if _, err := db.AccountForCode(ctx, a.Login, code, now); err != nil {
		t.Error("the code ended", err)
	}
}

// Another account can have the login after a rename, so the hash must come from the ID.
func TestAccountHashFollowsTheID(t *testing.T) {
	db := openDB(t, t.TempDir())
	a, _ := account(t, db, ownLogin, "hash a")
	account(t, db, otherLogin, passB)
	put(t, db.db.pool, rename)
	put(t, db.db.pool, takeLogin)
	if got := hashOf(t, db, a); got != "hash a" {
		t.Error(got)
	}
	put(t, db.db.pool, "UPDATE accounts SET hash=''")
	if got := hashOf(t, db, a); got != noPassword {
		t.Error("an account without a password has the hash", got)
	}
	for _, id := range []string{"", "x", newReportID()} {
		if hash, err := db.AccountHash(t.Context(), Account{ID: id}); !errors.Is(err, sql.ErrNoRows) || hash != "" {
			t.Errorf("%q: %q %v", id, hash, err)
		}
	}
}

// Otherwise a stolen session shows which logins exist without the present password.
func TestWrongHashTellsNothingAboutALogin(t *testing.T) {
	db := openDB(t, t.TempDir())
	a := join(t, db, ownLogin, RoleUser)
	join(t, db, otherLogin, RoleUser)
	before := access(t, db.db)
	for _, checked := range []string{"x", noPassword, ""} {
		for _, login := range []string{otherLogin, strings.ToUpper(otherLogin), ownLogin, "free", "no login?", ""} {
			err := db.SetOwnLogin(t.Context(), a.token, a.Account, checked, login, time.Now())
			if !errors.Is(err, ErrDenied) {
				t.Errorf("%q with the hash %q: %v", login, checked, err)
			}
		}
	}
	wantAccessRows(t, db, before)
}
