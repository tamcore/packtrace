package store

import (
	"errors"
	"testing"
	"time"
)

// adminGrants has every change that gives a person the access of an admin. The account is a user, other is an admin.
func adminGrants(t *testing.T, db *Store, by Acting, account, other string) map[string]func() error {
	ctx, now := t.Context(), time.Now()
	return map[string]func() error{
		"new admin": func() error {
			_, _, err := db.AddAccount(ctx, by, "added", RoleAdmin, now)
			return err
		},
		"promotion": func() error { return db.SetRole(ctx, by, account, RoleAdmin, now) },
		"code of an admin": func() error {
			_, err := db.IssueAccountCode(ctx, by, other, now)
			return err
		},
	}
}

// A stolen session could otherwise create or take over an admin, and with it the first account.
func TestAdminAccessNeedsThePresentPassword(t *testing.T) {
	for name := range adminGrants(t, nil, Acting{}, "", "") {
		t.Run(name, func(t *testing.T) {
			db := openDB(t, t.TempDir())
			admin, other := join(t, db, adminLogin, RoleAdmin), join(t, db, otherLogin, RoleAdmin)
			a := join(t, db, ownLogin, RoleUser)
			put(t, db.db.pool, "UPDATE accounts SET hash='hash of another admin' WHERE id=?", other.ID)
			before := access(t, db.db)
			for checked, want := range map[string]error{"": ErrPresentPassword, "x": ErrDenied, noPassword: ErrDenied,
				"hash of another admin": ErrDenied} {
				by := Acting{admin.token, checked}
				if err := adminGrants(t, db, by, a.ID, other.ID)[name](); !errors.Is(err, want) {
					t.Errorf("with %q: %v", checked, err)
				}
			}
			wantAccessRows(t, db, before)
			if err := adminGrants(t, db, admin.acting(), a.ID, other.ID)[name](); err != nil {
				t.Error("with the present password:", err)
			}
		})
	}
}

func TestOtherChangesNeedNoPassword(t *testing.T) {
	ctx, now := t.Context(), time.Now()
	db := openDB(t, t.TempDir())
	admin, a, b := join(t, db, adminLogin, RoleAdmin), join(t, db, ownLogin, RoleUser), join(t, db, otherLogin, RoleAdmin)
	by := Acting{Token: admin.token}
	_, _, added := db.AddAccount(ctx, by, "added", RoleUser, now)
	_, code := db.IssueAccountCode(ctx, by, a.ID, now)
	if err := errors.Join(added, code, db.SetLogin(ctx, by.Token, b.ID, renamed, now),
		db.SetRole(ctx, by, b.ID, RoleUser, now), db.DeleteAccount(ctx, by.Token, b.ID, now)); err != nil {
		t.Error(err)
	}
}

// Another process changes the password of the admin or the role of the account while the request waits.
func TestGrantChecksThePasswordAndTheRoleAgain(t *testing.T) {
	password := "UPDATE accounts SET hash='changed' WHERE login='" + adminLogin + "'"
	for name := range adminGrants(t, nil, Acting{}, "", "") {
		one, two := servers(t)
		admin, other := join(t, one, adminLogin, RoleAdmin), join(t, one, otherLogin, RoleAdmin)
		a := join(t, one, ownLogin, RoleUser)
		after, err := during(t, one, []string{password}, adminGrants(t, two, admin.acting(), a.ID, other.ID)[name])
		if !errors.Is(err, ErrDenied) {
			t.Errorf("%s after a new password: %v", name, err)
		}
		wantAccessRows(t, one, after)
	}
	one, two := servers(t)
	admin, a := join(t, one, adminLogin, RoleAdmin), join(t, one, ownLogin, RoleUser)
	after, err := during(t, one, []string{"UPDATE accounts SET role='admin'" + ofOwnLogin}, func() error {
		_, err := two.IssueAccountCode(t.Context(), Acting{Token: admin.token}, a.ID, time.Now())
		return err
	})
	if !errors.Is(err, ErrPresentPassword) {
		t.Error("a code for a user who became an admin:", err)
	}
	wantAccessRows(t, one, after)
}
