package store

import (
	"reflect"
	"testing"
	"time"
)

func TestAccountsShowsTheStateOfEachAccount(t *testing.T) {
	db, now := openDB(t, t.TempDir()), time.Now()
	if list, err := db.Accounts(t.Context(), now); err != nil || len(list) != 0 {
		t.Fatal(list, err)
	}
	car, _ := vehicles(t)
	h := accountHistory(t, db, otherLogin, car) // no password, and its code has ended
	seed(t, db, h.v, now)
	vinHistory(t, db, car)
	admin, a := join(t, db, adminLogin, RoleAdmin), join(t, db, ownLogin, RoleUser)
	codeFor(t, db, admin, a.ID)
	list, err := db.Accounts(t.Context(), now)
	if err != nil || len(list) != 3 {
		t.Fatal(list, err)
	}
	if left := list[2].CodeEnd.Sub(now); left < SetupTTL-time.Minute || left > SetupTTL+time.Minute {
		t.Error("the code ends in", left)
	}
	list[2].CodeEnd = time.Time{}
	want := []AccountEntry{{Account: admin.Account, HasPassword: true},
		{Account: Account{h.v.Owner, otherLogin, RoleUser}, Reports: 2, Tests: 1}, {Account: a.Account, HasPassword: true}}
	if !reflect.DeepEqual(list, want) {
		t.Errorf("got  %v\nwant %v", list, want)
	}
}
