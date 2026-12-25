package store

import (
	"fmt"
	"reflect"
	"testing"
	"time"

	"github.com/tamcore/packtrace/internal/battery"
)

// testsOnly returns a vehicle with a remembered profile and two battery tests, but without a report.
func testsOnly(t *testing.T, db *Store, admin person, account, former bool, ref battery.Ref) Vehicle {
	t.Helper()
	v, _ := vehicles(t)
	if account {
		owner := join(t, db, ownLogin, RoleUser)
		var err error
		if v, err = db.AddVehicle(t.Context(), owner.token, owner.ID, v, time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	if !account {
		rememberOld(t, db, v, ref)
	} else if err := db.Remember(t.Context(), session(t, db, v), v, time.Now(), ref); err != nil {
		t.Fatal(err)
	}
	enter(t, db, v, workshop("2026-05-01"))
	enter(t, db, v, workshop("2026-06-01"))
	if former {
		if err := db.DeleteAccount(t.Context(), admin.token, v.Owner, time.Now()); err != nil {
			t.Fatal(err)
		}
		v.Owner = ""
	}
	return v
}

func TestAssignedBatteryTestKeepsTheProfileOfTheSource(t *testing.T) {
	ref := battery.Ref{ID: "synthetic", Version: 1}
	for _, c := range []struct{ account, former bool }{{false, false}, {true, false}, {true, true}} {
		t.Run(fmt.Sprintf("account %v, deleted %v", c.account, c.former), func(t *testing.T) {
			ctx, db := t.Context(), openDB(t, t.TempDir())
			admin, target := join(t, db, adminLogin, RoleAdmin), join(t, db, "target", RoleUser)
			from := testsOnly(t, db, admin, c.account, c.former, ref)
			before, err := db.Tests(ctx, from)
			if err != nil || len(before) != 2 {
				t.Fatal(before, err)
			}
			car, _ := vehicles(t)
			one := Selection{From: from, Tests: []string{before[0].ID}}
			to, err := db.Assign(ctx, admin.token, one, target.ID, car, time.Now())
			if err != nil {
				t.Fatal(err)
			}
			for _, want := range []struct {
				v     Vehicle
				ref   *battery.Ref
				tests []TestEntry
			}{{from, &ref, before[1:]}, {to, nil, before[:1]}} {
				got, err := db.Preference(ctx, want.v)
				tests, failed := db.Tests(ctx, want.v)
				if err != nil || failed != nil || !reflect.DeepEqual(got, want.ref) || !reflect.DeepEqual(tests, want.tests) {
					t.Error(want.v.Owner, got, tests, err, failed)
				}
			}
		})
	}
}
