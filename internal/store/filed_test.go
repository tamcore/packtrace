package store

import (
	"database/sql"
	"errors"
	"slices"
	"testing"
	"time"
)

// owners has the same VIN three times: for an account, for a deleted account and as a VIN history.
func owners(t *testing.T) (db *Store, own, former, public history) {
	t.Helper()
	db = openDB(t, t.TempDir())
	car, _ := vehicles(t)
	admin := join(t, db, adminLogin, RoleAdmin)
	own, former = accountHistory(t, db, ownLogin, car), accountHistory(t, db, otherLogin, car)
	public = vinHistory(t, db, car)
	if err := db.DeleteAccount(t.Context(), admin.token, former.v.Owner, time.Now()); err != nil {
		t.Fatal(err)
	}
	former.v.Owner = ""
	return db, own, former, public
}

func TestAdminFindsEachEntryAtItsPlace(t *testing.T) {
	db, own, former, public := owners(t)
	ctx := t.Context()
	for place, h := range map[string]history{ownLogin + " · Vehicle 1 · VIN ending " + own.v.Suffix: own,
		"Deleted account · Vehicle 1 · VIN ending " + own.v.Suffix: former, "VIN history " + public.v.Key[:8]: public} {
		report, err := db.ReportOf(ctx, h.report)
		test, failed := db.TestOf(ctx, h.entry)
		if err != nil || failed != nil {
			t.Fatal(err, failed)
		}
		for _, f := range []Filed{report, test} {
			if f.Place() != place || f.Vehicle.Key != h.v.Key || f.Vehicle.Owner != h.v.Owner || f.Created.IsZero() {
				t.Errorf("%s: %+v", place, f)
			}
		}
		if test.Test.Provider == "" {
			t.Error("a test without its values")
		}
	}
	for _, id := range []string{"", "x", "\x00", "\xff", newReportID(), randomID(), own.v.Key} {
		_, err := db.ReportOf(ctx, id)
		_, failed := db.TestOf(ctx, id)
		if !errors.Is(err, sql.ErrNoRows) || !errors.Is(failed, sql.ErrNoRows) {
			t.Errorf("%q: %v %v", id, err, failed)
		}
	}
}

// everyone returns the IDs of the entries for an admin.
func everyone(t *testing.T, db *Store, unowned bool) []string {
	t.Helper()
	items, total, err := db.AllEntries(t.Context(), unowned, 1)
	if err != nil || total != len(items) {
		t.Fatal(total, len(items), err)
	}
	out := make([]string, len(items))
	for i, item := range items {
		if item.Report != nil {
			out[i] = item.Report.ID
		} else {
			out[i] = item.Test.ID
		}
		if unowned && item.Vehicle.Owner != "" || item.Vehicle.Key == "" {
			t.Error("wrong place", item.Vehicle)
		}
	}
	return out
}

func TestEntriesOfAllOwners(t *testing.T) {
	db, own, former, public := owners(t)
	late := seed(t, db, own.v, time.Now().Add(time.Hour))
	early := seed(t, db, public.v, time.Unix(0, 0))
	all, left := everyone(t, db, false), everyone(t, db, true)
	if len(all) != 8 || all[0] != late || slices.Index(all, public.report) > slices.Index(all, early) {
		t.Error(all)
	}
	if len(left) != 5 || !slices.Contains(left, former.report) || !slices.Contains(left, former.entry) {
		t.Fatal(left)
	}
	end := slices.Index(left, early) + 1
	if together := left[max(0, end-3):end]; !slices.Contains(together, public.report) ||
		!slices.Contains(together, public.entry) {
		t.Error("the entries of a vehicle are not together:", left)
	}
}

func TestOwnership(t *testing.T) {
	db, own, _, _ := owners(t)
	got, err := db.Ownership(t.Context())
	if want := (Ownership{2, 0, 1, 1, 1, 1}); err != nil || got != want {
		t.Errorf("%+v %v", got, err)
	}
	logins, err := db.Logins(t.Context())
	if err != nil || len(logins) != 2 || logins[own.v.Owner] != ownLogin {
		t.Error(logins, err)
	}
}
