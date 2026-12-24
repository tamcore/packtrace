package store

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/tamcore/packtrace/internal/battery"
)

// removals are the two ways to take the rights of an account away.
func removals(ctx context.Context, db *Store, token, id string) map[string]func() error {
	return map[string]func() error{
		"role":     func() error { return db.SetRole(ctx, token, id, RoleUser, time.Now()) },
		"deletion": func() error { return db.DeleteAccount(ctx, token, id, time.Now()) },
	}
}

func TestRemovedAdminLosesOnlyItsOwnAccess(t *testing.T) {
	ctx, now := t.Context(), time.Now()
	for how := range removals(ctx, nil, "", "") {
		t.Run(how, func(t *testing.T) {
			db := openDB(t, t.TempDir())
			admin, former := join(t, db, adminLogin, RoleAdmin), join(t, db, "former", RoleAdmin)
			a := join(t, db, ownLogin, RoleUser)
			own, other := codeFor(t, db, former, former.ID), codeFor(t, db, former, a.ID)
			if err := removals(ctx, db, admin.token, former.ID)[how](); err != nil {
				t.Fatal(err)
			}
			if _, err := db.SignedIn(ctx, former.token, now); !errors.Is(err, sql.ErrNoRows) {
				t.Error("the session is open", err)
			}
			if _, err := db.AccountForCode(ctx, former.Login, own, now); !errors.Is(err, ErrDenied) {
				t.Error("found the code", err)
			}
			if _, err := db.UseAccountCode(ctx, former.Account, own, newHash, now); !errors.Is(err, ErrDenied) {
				t.Error("used the code", err)
			}
			if _, err := db.SignedIn(ctx, a.token, now); err != nil {
				t.Error("the session of another account ended", err)
			}
			if _, err := db.UseAccountCode(ctx, a.Account, other, newHash, now); err != nil {
				t.Error("the code of another account ended", err)
			}
		})
	}
}

func TestLastAdminStays(t *testing.T) {
	ctx, now := t.Context(), time.Now()
	db := openDB(t, t.TempDir())
	admin := join(t, db, adminLogin, RoleAdmin)
	// This admin has no password yet, so nobody could sign in.
	second, code, err := db.AddAccount(ctx, admin.token, "second", RoleAdmin, now)
	if err != nil {
		t.Fatal(err)
	}
	codeFor(t, db, admin, admin.ID) // the refusal must also keep the code and the sessions
	before := access(t, db.db)
	for how, remove := range removals(ctx, db, admin.token, admin.ID) {
		if err := remove(); !errors.Is(err, ErrLastAdmin) {
			t.Errorf("%s: %v", how, err)
		}
	}
	wantAccessRows(t, db, before)
	token, err := db.UseAccountCode(ctx, second, code, newHash, now)
	if err != nil {
		t.Fatal(err)
	}
	if err = db.SetRole(ctx, admin.token, admin.ID, RoleUser, now); err != nil {
		t.Error("another admin has a password now", err)
	}
	if err = db.DeleteAccount(ctx, token, second.ID, now); !errors.Is(err, ErrLastAdmin) {
		t.Error("deleted the last admin", err)
	}
}

func TestTwoAdminsCannotRemoveEachOther(t *testing.T) {
	ctx := t.Context()
	one, two := servers(t)
	for how := range removals(ctx, nil, "", "") {
		for i := range rounds {
			put(t, one.db.pool, "DELETE FROM account_sessions")
			put(t, one.db.pool, "DELETE FROM accounts")
			a, b := join(t, one, ownLogin, RoleAdmin), join(t, one, otherLogin, RoleAdmin)
			var won atomic.Int64
			try := func(db *Store, p person, id string) func() {
				return func() {
					switch err := removals(ctx, db, p.token, id)[how](); {
					case err == nil:
						won.Add(1)
					case !errors.Is(err, ErrDenied) && !errors.Is(err, ErrLastAdmin) && !errors.Is(err, sql.ErrNoRows):
						t.Error(err)
					}
				}
			}
			together(try(one, a, b.ID), try(two, b, a.ID), try(two, a, a.ID), try(one, b, b.ID))
			admins := lines(t, one.db, "SELECT id FROM accounts WHERE role='admin'")
			// Two requests can take the role from the same admin. The second one then changes nothing.
			if won.Load() < 1 || len(admins) != 1 {
				t.Fatal(how, "round", i, "removals", won.Load(), "admins", len(admins))
			}
		}
	}
}

// withoutOwnerText returns the rows of a table after its owner is gone.
func withoutOwnerText(rows []string, owner string) []string {
	out := make([]string, len(rows))
	for i, row := range rows {
		out[i] = strings.ReplaceAll(row, owner, "<nil>")
	}
	slices.Sort(out)
	return out
}

func TestDeletedAccountLeavesItsReportsToTheAdmins(t *testing.T) {
	ctx := t.Context()
	db := openDB(t, t.TempDir())
	car, _ := vehicles(t)
	admin := join(t, db, adminLogin, RoleAdmin)
	a, b, public := accountHistory(t, db, ownLogin, car), accountHistory(t, db, otherLogin, car), vinHistory(t, db, car)
	seed(t, db, a.v, time.Unix(0, 0))
	tables, before := append(slices.Clone(replacedTables), "vehicles"), map[string][]string{}
	for _, table := range tables {
		before[table] = withoutOwnerText(dump(t, db.db.pool, table), a.v.Owner)
	}
	if err := db.DeleteAccount(ctx, admin.token, a.v.Owner, time.Now()); err != nil {
		t.Fatal(err)
	}
	for _, table := range tables {
		if got := dump(t, db.db.pool, table); !slices.Equal(got, before[table]) {
			t.Errorf("%s: got\n%s\nwant\n%s", table, strings.Join(got, "\n"), strings.Join(before[table], "\n"))
		}
	}
	if err := sameOwners(ctx, db.db.pool); err != nil {
		t.Error(err)
	}
	if got := strings.Join(access(t, db.db), "\n"); strings.Contains(got, a.v.Owner) {
		t.Error("the account still has access", got)
	}
	a.v.Owner = ""
	for name, h := range map[string]history{"deleted account": a, "account B": b, "VIN history": public} {
		for method, read := range ownerReads(t, db, h.v, h) {
			if found, err := read(); !found || err != nil {
				t.Errorf("%s: %s finds nothing: %v", name, method, err)
			}
		}
	}
}

func TestNewAccountWithAnOldLoginSeesNothing(t *testing.T) {
	ctx, now := t.Context(), time.Now()
	db := openDB(t, t.TempDir())
	car, _ := vehicles(t)
	admin := join(t, db, adminLogin, RoleAdmin)
	a := accountHistory(t, db, ownLogin, car)
	if err := db.DeleteAccount(ctx, admin.token, a.v.Owner, now); err != nil {
		t.Fatal(err)
	}
	next, _, err := db.AddAccount(ctx, admin.token, ownLogin, RoleUser, now)
	if err != nil || next.ID == a.v.Owner {
		t.Fatal(next, err)
	}
	for _, id := range []string{next.ID, a.v.Owner} {
		v := a.v
		v.Owner = id
		for method, read := range ownerReads(t, db, v, a) {
			if found, _ := read(); found {
				t.Errorf("%s finds data of the deleted account", method)
			}
		}
	}
}

func TestInterruptedDeletionChangesNothing(t *testing.T) {
	db := openDB(t, t.TempDir())
	car, _ := vehicles(t)
	admin := join(t, db, adminLogin, RoleAdmin)
	a := accountHistory(t, db, ownLogin, car)
	before := state(t, db.db.pool)
	ctx, cancel := context.WithCancel(t.Context())
	EndBeforeCommit(t, cancel)
	if err := db.DeleteAccount(ctx, admin.token, a.v.Owner, time.Now()); err == nil {
		t.Fatal("not interrupted")
	}
	wantState(t, db.db.pool, before)
}

func TestNoWriteForADeletedAccount(t *testing.T) {
	db := openDB(t, t.TempDir())
	admin := join(t, db, adminLogin, RoleAdmin)
	car, _ := vehicles(t)
	h := accountHistory(t, db, ownLogin, car)
	if err := db.DeleteAccount(t.Context(), admin.token, h.v.Owner, time.Now()); err != nil {
		t.Fatal(err)
	}
	before := state(t, db.db.pool)
	if _, err := db.Save(t.Context(), h.v, time.Now(), battery.Report{}, assumed(t), rawPair(), ""); err == nil {
		t.Error("saved a report for a deleted account")
	}
	wantState(t, db.db.pool, before)
}
