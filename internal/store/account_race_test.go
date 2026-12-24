package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// selfChanges has the changes that an account can make itself. The code is the open one of the account.
func selfChanges(ctx context.Context, db *Store, a person, code string, now time.Time) map[string]func() error {
	return map[string]func() error{
		useCode: func() error {
			_, err := db.UseAccountCode(ctx, a.Account, code, newHash, now)
			return err
		},
		"SetAccountPassword": func() error {
			_, err := db.SetAccountPassword(ctx, a.token, a.Account, oldHash, newHash, now)
			return err
		},
		"SetOwnLogin":       func() error { return db.SetOwnLogin(ctx, a.token, a.Account, oldHash, "wanted", now) },
		"SignOutEverywhere": func() error { return db.SignOutEverywhere(ctx, a.token, a.Account, now) },
	}
}

// Another process changes the account after the slow check, while the request waits for the lock.
func TestChangeDuringTheSlowCheckIsRefused(t *testing.T) {
	const all = useCode + " SetAccountPassword SetOwnLogin SignOutEverywhere"
	of := func(table string) string {
		return "DELETE FROM " + table + " WHERE account=(SELECT id FROM accounts" + ofOwnLogin + ")"
	}
	password := "UPDATE accounts SET hash='changed'" + ofOwnLogin
	for name, c := range map[string]struct {
		changes []string
		refused string
	}{
		"password, which ends the code and the sessions": {
			[]string{password, of("account_codes"), of("account_sessions")}, all},
		"hash alone":     {[]string{password}, "SetAccountPassword SetOwnLogin"},
		"sessions alone": {[]string{of("account_sessions")}, "SetAccountPassword SetOwnLogin SignOutEverywhere"},
		"code replaced":  {[]string{"UPDATE account_codes SET digest='x'"}, useCode},
		"deleted": {[]string{of("account_codes"), of("account_sessions"), "DELETE FROM accounts" + ofOwnLogin},
			all},
		"other login":                         {[]string{rename}, useCode},
		"other login, and B gets the old one": {[]string{rename, takeLogin}, useCode},
	} {
		for method := range selfChanges(t.Context(), nil, person{}, "", time.Time{}) {
			t.Run(name+"/"+method, func(t *testing.T) {
				one, two := servers(t)
				admin := join(t, one, adminLogin, RoleAdmin)
				a, b := join(t, one, ownLogin, RoleUser), join(t, one, otherLogin, RoleUser)
				code := codeFor(t, one, admin, a.ID)
				codeFor(t, one, admin, b.ID)
				after, err := during(t, one, c.changes, selfChanges(t.Context(), two, a, code, time.Now())[method])
				if !strings.Contains(c.refused, method) {
					if err != nil {
						t.Error("refused", err)
					}
					return
				}
				if !errors.Is(err, ErrDenied) {
					t.Error("not refused:", err)
				}
				wantAccessRows(t, one, after)
				if strings.HasPrefix(name, "other login") {
					again := a.Account
					again.Login = renamed
					if _, err = one.UseAccountCode(t.Context(), again, code, newHash, time.Now()); err != nil {
						t.Error("the code does not work with the new login", err)
					}
				}
			})
		}
	}
}

// during applies the changes while try waits for the lock. It returns the rows from right after the changes.
func during(t *testing.T, db *Store, changes []string, try func() error) (after []string, err error) {
	t.Helper()
	done := make(chan error, 1)
	err = db.exclusive(t.Context(), everything, func(tx *sql.Tx) error {
		go func() { done <- try() }()
		time.Sleep(100 * time.Millisecond)
		for _, change := range changes {
			if _, err := tx.ExecContext(t.Context(), change); err != nil {
				return err
			}
		}
		after = access(t, tx)
		return nil
	})
	if err != nil {
		t.Error(err)
	}
	return after, <-done
}

func TestAccountAccessThatEndsDuringTheWaitIsRefused(t *testing.T) {
	ctx := t.Context()
	one, two := servers(t)
	admin, a := join(t, one, adminLogin, RoleAdmin), join(t, one, ownLogin, RoleUser)
	soon := time.Now().Add(2 * time.Second)
	code, err := one.IssueAccountCode(ctx, admin.acting(), a.ID, soon.Add(-SetupTTL))
	if err != nil {
		t.Fatal(err)
	}
	a.token = signIn(t, one, a.Account, oldHash, false, soon.Add(-AccountTTL))
	admin.token = signIn(t, one, admin.Account, oldHash, false, soon.Add(-AccountTTL))
	before, now := access(t, one.db), time.Now()
	changes := selfChanges(ctx, two, a, code, now)
	tasks := make([]func(), 0, len(changes)+1)
	for name, change := range changes {
		tasks = append(tasks, func() {
			if err := change(); !errors.Is(err, ErrDenied) {
				t.Errorf("%s: %v", name, err)
			}
		})
	}
	hold(t, one, append(tasks, func() {
		if _, err := two.IssueAccountCode(ctx, admin.acting(), a.ID, now); !errors.Is(err, ErrDenied) {
			t.Error("an ended session of an admin issued a code", err)
		}
	})...)
	wantAccessRows(t, one, before)
}

func TestNewAccessStartsAfterTheWait(t *testing.T) {
	ctx := t.Context()
	one, two := servers(t)
	admin, a := join(t, one, adminLogin, RoleAdmin), join(t, one, ownLogin, RoleUser)
	b := join(t, one, otherLogin, RoleUser)
	code, now := codeFor(t, one, admin, a.ID), time.Now()
	var tokens [2]string
	hold(t, one, func() {
		var err error
		if tokens[0], err = two.UseAccountCode(ctx, a.Account, code, newHash, now); err != nil {
			t.Error(err)
		}
	}, func() {
		var err error
		if tokens[1], err = two.SetAccountPassword(ctx, b.token, b.Account, oldHash, newHash, now); err != nil {
			t.Error(err)
		}
	}, func() {
		if _, err := two.IssueAccountCode(ctx, admin.acting(), admin.ID, now); err != nil {
			t.Error(err)
		}
	})
	for _, token := range tokens {
		if end, err := one.SessionEnd(ctx, token, now); err != nil || end.Unix() < now.Add(AccountTTL).Unix()+2 {
			t.Error("the session is shorter than its time", end, err)
		}
	}
	var end int64
	err := one.db.QueryRowContext(ctx, "SELECT expires FROM account_codes").Scan(&end)
	if err != nil || end < now.Add(SetupTTL).Unix()+2 {
		t.Error("the code is shorter than its time", end, err)
	}
}

// Two uses of a code, and a password change at the same time: exactly one wins.
func TestOneOfSeveralAccountChangesWins(t *testing.T) {
	ctx := t.Context()
	one, two := servers(t)
	admin, a := join(t, one, adminLogin, RoleAdmin), join(t, one, ownLogin, RoleUser)
	for i := range rounds {
		put(t, one.db.pool, "UPDATE accounts SET hash=?", oldHash)
		a.token = signIn(t, one, a.Account, oldHash, false, time.Now())
		code := codeFor(t, one, admin, a.ID)
		var won atomic.Int64
		try := func(db *Store, method string) func() {
			return func() {
				switch err := selfChanges(ctx, db, a, code, time.Now())[method](); {
				case err == nil:
					won.Add(1)
				case !errors.Is(err, ErrDenied):
					t.Error(err)
				}
			}
		}
		tasks := []func(){try(one, useCode), try(two, useCode)}
		if i%2 == 0 {
			tasks = append(tasks, try(one, "SetAccountPassword"), try(two, "SetAccountPassword"))
		}
		together(tasks...)
		n := len(lines(t, one.db, "SELECT digest FROM account_sessions WHERE account='"+a.ID+"'"))
		if won.Load() != 1 || n != 1 {
			t.Fatal("round", i, "changes", won.Load(), "sessions", n)
		}
		if n := rowCount(t, one, "account_codes"); n != 0 {
			t.Fatal("round", i, "codes", n)
		}
	}
}
