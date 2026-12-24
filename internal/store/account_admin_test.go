package store

import (
	"context"
	"database/sql"
	"errors"
	"maps"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// adminChanges has every method that needs an admin, for one other account.
func adminChanges(ctx context.Context, db *Store, token, id string, now time.Time) map[string]func() error {
	return map[string]func() error{
		addMethod: func() error {
			_, _, err := db.AddAccount(ctx, Acting{token, oldHash}, "added", RoleUser, now)
			return err
		},
		"IssueAccountCode": func() error {
			_, err := db.IssueAccountCode(ctx, Acting{token, oldHash}, id, now)
			return err
		},
		"SetLogin":      func() error { return db.SetLogin(ctx, token, id, renamed, now) },
		"SetRole":       func() error { return db.SetRole(ctx, Acting{token, oldHash}, id, RoleAdmin, now) },
		"DeleteAccount": func() error { return db.DeleteAccount(ctx, token, id, now) },
	}
}

// accountChanges has every method that changes an account.
func accountChanges(t *testing.T, db *Store, now time.Time) map[string]func(string) error {
	t.Helper()
	admin, a, b := join(t, db, adminLogin, RoleAdmin), join(t, db, otherLogin, RoleUser), join(t, db, "third", RoleUser)
	all := selfChanges(t.Context(), db, a, codeFor(t, db, admin, a.ID), now)
	maps.Copy(all, adminChanges(t.Context(), db, admin.token, b.ID, now))
	all["IssueAdminCode"] = func() error {
		_, err := db.IssueAdminCode(t.Context(), adminLogin, now)
		return err
	}
	out := map[string]func(string) error{}
	for name, change := range all {
		out[name] = func(string) error { return change() }
	}
	return out
}

// A change that concerns more than one account must wait for every other write, also for one of an unknown account.
func TestChangesOfSeveralAccountsKeepOutAllWrites(t *testing.T) {
	const ofOneAccount = useCode + " SetAccountPassword SignOutEverywhere"
	one, two := servers(t)
	for name, change := range accountChanges(t, two, time.Now()) {
		done := make(chan struct{})
		err := one.exclusive(t.Context(), newReportID(), func(*sql.Tx) error {
			go func() {
				defer close(done)
				_ = change("")
			}()
			select {
			case <-done:
				if !strings.Contains(ofOneAccount, name) {
					t.Error(name, "did not wait")
				}
			case <-time.After(100 * time.Millisecond):
			}
			return nil
		})
		if err != nil {
			t.Error(err)
		}
		<-done
	}
}

func TestOnlyALiveAdminChangesAccounts(t *testing.T) {
	ctx, now := t.Context(), time.Now()
	for name := range adminChanges(ctx, nil, "", "", now) {
		t.Run(name, func(t *testing.T) {
			db := openDB(t, t.TempDir())
			admin, a := join(t, db, adminLogin, RoleAdmin), join(t, db, ownLogin, RoleUser)
			former := join(t, db, otherLogin, RoleAdmin)
			put(t, db.db.pool, "UPDATE accounts SET role='user' WHERE id=?", former.ID)
			v, _ := vehicles(t)
			ended := signIn(t, db, admin.Account, oldHash, false, now)
			if err := db.SignOut(ctx, ended); err != nil {
				t.Fatal(err)
			}
			tokens := map[string]string{"user": a.token, "former admin": former.token, "ended": ended, "none": "",
				"VIN session": session(t, db, v)}
			before := access(t, db.db)
			for who, token := range tokens {
				if err := adminChanges(ctx, db, token, a.ID, now)[name](); !errors.Is(err, ErrDenied) {
					t.Errorf("%s: %v", who, err)
				}
			}
			for _, id := range []string{"", "x", strings.ToUpper(a.ID), newReportID()} {
				err := adminChanges(ctx, db, admin.token, id, now)[name]
				if name == addMethod {
					break
				}
				if err := err(); !errors.Is(err, sql.ErrNoRows) {
					t.Errorf("%q: %v", id, err)
				}
			}
			wantAccessRows(t, db, before)
			if err := adminChanges(ctx, db, admin.token, a.ID, now)[name](); err != nil {
				t.Error("an admin was refused", err)
			}
			if slices.Equal(access(t, db.db), before) {
				t.Error("changed nothing")
			}
		})
	}
}

func TestNewAccountSetsItsPasswordWithItsCode(t *testing.T) {
	ctx, now := t.Context(), time.Now()
	db := openDB(t, t.TempDir())
	admin := join(t, db, adminLogin, RoleAdmin)
	for role, login := range map[string]string{RoleUser: "Synthetic.Owner", RoleAdmin: "second"} {
		a, code, err := db.AddAccount(ctx, admin.acting(), login, role, now)
		if err != nil {
			t.Fatal(err)
		}
		wantUUIDv7(t, a.ID)
		if want := strings.ToLower(login); a.Login != want || a.Role != role {
			t.Error(a)
		}
		if got := hashOf(t, db, a); got != noPassword {
			t.Error("a new account has the hash", got)
		}
		if got, err := db.AccountForCode(ctx, a.Login, code, now); err != nil || got != a {
			t.Fatal(got, err)
		}
		token, err := db.UseAccountCode(ctx, a, code, newHash, now)
		if err != nil {
			t.Fatal(err)
		}
		wantSession(t, db, a, token)
	}
}

func TestInvalidOrTakenLoginIsRefused(t *testing.T) {
	ctx, now := t.Context(), time.Now()
	db := openDB(t, t.TempDir())
	admin := join(t, db, adminLogin, RoleAdmin)
	join(t, db, "second", RoleUser)
	before := access(t, db.db)
	for name, c := range map[string]struct {
		login, role string
		want        error
	}{
		"taken": {"SECOND", RoleUser, ErrLoginTaken}, "form": {"x", RoleUser, ErrLogin}, "role": {"third", "owner", nil},
	} {
		a, code, err := db.AddAccount(ctx, admin.acting(), c.login, c.role, now)
		if err == nil || !errors.Is(err, c.want) && c.want != nil || a != (Account{}) || code != "" {
			t.Errorf("%s: %v %v", name, a, err)
		}
	}
	if err := db.SetLogin(ctx, admin.token, admin.ID, "second", now); !errors.Is(err, ErrLoginTaken) {
		t.Error(err)
	}
	if err := db.SetLogin(ctx, admin.token, admin.ID, "no login!", now); !errors.Is(err, ErrLogin) {
		t.Error(err)
	}
	wantAccessRows(t, db, before)
}

func TestSetLoginKeepsTheSessionsAndTheCode(t *testing.T) {
	ctx, now := t.Context(), time.Now()
	db := openDB(t, t.TempDir())
	admin, a := join(t, db, adminLogin, RoleAdmin), join(t, db, ownLogin, RoleUser)
	code := codeFor(t, db, admin, a.ID)
	if err := db.SetLogin(ctx, admin.token, a.ID, "Renamed", now); err != nil {
		t.Fatal(err)
	}
	a.Login = renamed
	if got, err := db.SignedIn(ctx, a.token, now); err != nil || got != a.Account {
		t.Error(got, err)
	}
	if got, err := db.AccountForCode(ctx, renamed, code, now); err != nil || got != a.Account {
		t.Error(got, err)
	}
}

func TestNewRoleEndsTheAccessOfTheAccount(t *testing.T) {
	ctx, now := t.Context(), time.Now()
	db := openDB(t, t.TempDir())
	admin, a, b := join(t, db, adminLogin, RoleAdmin), join(t, db, ownLogin, RoleUser), join(t, db, otherLogin, RoleUser)
	code, other := codeFor(t, db, admin, a.ID), codeFor(t, db, admin, b.ID)
	before := access(t, db.db)
	if err := db.SetRole(ctx, admin.acting(), a.ID, RoleUser, now); !errors.Is(err, ErrSameRole) {
		t.Error(err)
	}
	if err := db.SetRole(ctx, admin.acting(), a.ID, "owner", now); err == nil {
		t.Error("accepted an unknown role")
	}
	wantAccessRows(t, db, before)
	if err := db.SetRole(ctx, admin.acting(), a.ID, RoleAdmin, now); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SignedIn(ctx, a.token, now); !errors.Is(err, sql.ErrNoRows) {
		t.Error("the session is open", err)
	}
	if _, err := db.AccountForCode(ctx, a.Login, code, now); !errors.Is(err, ErrDenied) {
		t.Error("the code works", err)
	}
	if _, err := db.AccountForCode(ctx, b.Login, other, now); err != nil {
		t.Error("the code of another account ended", err)
	}
	a.Role = RoleAdmin
	if got, err := db.SignedIn(ctx, signIn(t, db, a.Account, oldHash, false, now), now); err != nil || got != a.Account {
		t.Error("the password does not work any more", got, err)
	}
}

func TestOneOfTwoAccountsGetsALogin(t *testing.T) {
	ctx := t.Context()
	one, two := servers(t)
	a, b := join(t, one, ownLogin, RoleUser), join(t, one, otherLogin, RoleUser)
	var won, taken atomic.Int64
	try := func(db *Store, p person) func() {
		return func() {
			switch err := db.SetOwnLogin(ctx, p.token, p.Account, oldHash, "wanted", time.Now()); {
			case err == nil:
				won.Add(1)
			case errors.Is(err, ErrLoginTaken):
				taken.Add(1)
			default:
				t.Error(err)
			}
		}
	}
	together(try(one, a), try(two, b))
	if won.Load() != 1 || taken.Load() != 1 {
		t.Error(won.Load(), "renames,", taken.Load(), "refused")
	}
}

// The command finds the login, checks the role and stores the code in one transaction.
func TestAdminCodeGoesToTheAdminWhoHasTheLogin(t *testing.T) {
	role := func(login, role string) string {
		return "UPDATE accounts SET role='" + role + "' WHERE login='" + login + "'"
	}
	for name, c := range map[string]struct {
		changes []string
		winner  string // the former login of the account that gets the code
	}{
		"no change":                  {nil, ownLogin},
		"moved to a user":            {[]string{rename, takeLogin}, ""},
		"moved to another admin":     {[]string{role(otherLogin, RoleAdmin), rename, takeLogin}, otherLogin},
		"free":                       {[]string{rename}, ""},
		"the admin lost the role":    {[]string{role(ownLogin, RoleUser)}, ""},
		"the user got the admin one": {[]string{role(ownLogin, RoleUser), role(otherLogin, RoleAdmin)}, ""},
	} {
		t.Run(name, func(t *testing.T) {
			ctx := t.Context()
			one, two := servers(t)
			people := map[string]person{ownLogin: join(t, one, ownLogin, RoleAdmin),
				otherLogin: join(t, one, otherLogin, RoleUser)}
			code := ""
			after, err := during(t, one, c.changes, func() (err error) {
				code, err = two.IssueAdminCode(ctx, ownLogin, time.Now())
				return err
			})
			if c.winner == "" {
				if !errors.Is(err, sql.ErrNoRows) || code != "" {
					t.Error("not refused", err)
				}
				wantAccessRows(t, one, after)
				return
			}
			got, found := one.AccountForCode(ctx, ownLogin, code, time.Now())
			if err != nil || found != nil || got.ID != people[c.winner].ID {
				t.Error("the code is for", got, err, found)
			}
		})
	}
}
