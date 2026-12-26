package store

import (
	"database/sql"
	"errors"
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/tamcore/packtrace/internal/battery"
)

// history has one row in every table with an owner.
type history struct {
	v             Vehicle
	report, entry string
}

// entered is the interval that accountWithReport uses.
var entered = Bounds{"x", 1, 2}

func accountHistory(t *testing.T, db *Store, login string, car Vehicle) history {
	t.Helper()
	o := accountWithReport(t, db.db.pool, login, car)
	entry := lines(t, db.db, "SELECT id FROM independent_tests WHERE vehicle='"+o.vehicle+"'")
	return history{Vehicle{Key: o.vehicle, Suffix: car.Suffix, Owner: o.account}, o.report, entry[0]}
}

func vinHistory(t *testing.T, db *Store, v Vehicle) history {
	t.Helper()
	h := history{v, seed(t, db, v, time.Now()), enter(t, db, v, workshop("2026-05-04"))}
	put(t, db.db.pool, "INSERT INTO confirmations VALUES(?,'x',1,2,NULL,1)", h.report)
	put(t, db.db.pool, "INSERT INTO dashboards VALUES(?,'x',1,2,NULL,90,10,1)", h.report)
	put(t, db.db.pool, "INSERT INTO captures VALUES(?,NULL,?,1)", h.report, correctedDay)
	rememberOld(t, db, v, battery.Ref{ID: "x", Version: 1})
	return h
}

const (
	accountRow     = "account, no vehicle data"
	accountSession = "session of an account"
	ownTest        = "vehicles_test.go checks the owner"
	assignTest     = "assign_test.go checks the owner"
	ownRemoval     = "removal_test.go checks the owner"
	allRows        = "all rows, for the operator"
	forAdmin       = "all rows, for an admin"
	noRows         = "no rows"
)

// withoutOwner has the methods that use no owner, each with a reason.
const passkeyRows = "rows of an account, see passkey_test.go"

var withoutOwner = map[string]string{
	"Publish":          "saves a public report, which has no owner",
	"Linked":           "finds only the public report of a link",
	"CreateFirstAdmin": accountRow, "DefaultPasswordWarning": accountRow, "AccountCredential": accountRow,
	"PasskeysOf": passkeyRows, "PasskeyUser": passkeyRows, "AddPasskey": passkeyRows, "RevokePasskey": passkeyRows,
	"SignInWithPasskey": passkeyRows,
	"SignIn":            accountSession, "SignedIn": accountSession, "SignOut": accountSession,
	"SessionEnd": accountSession, "Ready": noRows, "Close": noRows, "Name": noRows,
	"AddVehicle": ownTest, "Vehicles": ownTest, "VehicleByID": ownTest, "VehicleByVIN": ownTest,
	"VehicleOfReport": ownTest, "VehicleOfTest": ownTest, "NameVehicle": ownTest,
	"Mine":       "listing_test.go checks the owner",
	"AllEntries": forAdmin, "ReportOf": forAdmin, "TestOf": forAdmin,
	"Logins":    "all accounts, for an admin",
	"Ownership": allRows, "Stats": allRows, "Expire": allRows, "Backup": allRows, "Restore": allRows,
	"Accounts":     "all accounts, for an admin or the operator",
	"RemoveReport": ownRemoval, "RemoveVehicle": ownRemoval, "Contents": ownRemoval,
	"AccountHash": accountRow, "AccountForCode": accountRow, addMethod: accountRow, "SetLogin": accountRow,
	"SetRole": accountRow, "IssueAccountCode": accountRow, "IssueAdminCode": accountRow, useCode: accountRow,
	"SetAccountPassword": accountSession, "SetOwnLogin": accountSession, "SignOutEverywhere": accountSession,
	"Assign": assignTest, "DeleteUnowned": assignTest, "SameRecordings": assignTest,
	"Neighbours":    forAdmin,
	"DeleteAccount": "all rows of one account, see TestDeletedAccountLeavesItsReportsToTheAdmins",
}

type reads map[string]func() (bool, error)

// ownerReads tells for every method that reads whether it finds the data of h for v.
func ownerReads(t *testing.T, db *Store, v Vehicle, h history) reads {
	ctx := t.Context()
	get := func(raw bool, found func(Entry, []string) bool) func() (bool, error) {
		return func() (bool, error) {
			e, files, err := db.Get(ctx, v, h.report, raw)
			return err == nil && found(e, files), err
		}
	}
	out := reads{
		"Get":             get(false, func(e Entry, _ []string) bool { return e.ID == h.report }),
		"Get with inputs": get(true, func(_ Entry, files []string) bool { return len(files) > 0 }),
		"Get with a date": get(false, func(e Entry, _ []string) bool { return e.Corrected != "" }),
		"List": func() (bool, error) {
			list, err := db.List(ctx, v)
			return len(list) > 0, err
		},
		"Confirmed": func() (bool, error) {
			list, err := db.Confirmed(ctx, v, h.report)
			return len(list) > 0, err
		},
		"Dashboard": func() (bool, error) {
			d, err := db.Dashboard(ctx, v, h.report, entered)
			return d != nil, err
		},
		"Remove as a dry run": func() (bool, error) {
			size, err := db.Remove(ctx, v, h.report, ScopeReport, false)
			return size > 0, err
		},
	}
	maps.Copy(out, pastReads(t, db, v))
	maps.Copy(out, vehicleReads(t, db, v, h.entry))
	return out
}

func pastReads(t *testing.T, db *Store, v Vehicle) reads {
	past := func(found func([]Past, int) bool) func() (bool, error) {
		return func() (bool, error) {
			list, total, err := db.Past(t.Context(), v, 9)
			return found(list, total), err
		}
	}
	return reads{
		"Past":             past(func(list []Past, _ int) bool { return len(list) > 0 }),
		"Past with number": past(func(_ []Past, total int) bool { return total > 0 }),
		"Past with confirmations": past(func(list []Past, _ int) bool {
			return len(list) > 0 && len(list[0].Confirmed) > 0
		}),
		"Past with readings": past(func(list []Past, _ int) bool { return len(list) > 0 && len(list[0].Readings) > 0 }),
	}
}

// vehicleReads has the methods for data that belongs to the vehicle and not to a report.
func vehicleReads(t *testing.T, db *Store, v Vehicle, entry string) reads {
	ctx := t.Context()
	return reads{
		"Preference": func() (bool, error) {
			ref, err := db.Preference(ctx, v)
			return ref != nil, err
		},
		"Test": func() (bool, error) {
			e, err := db.Test(ctx, v, entry)
			return e.ID != "", err
		},
		"Tests": func() (bool, error) {
			list, err := db.Tests(ctx, v)
			return len(list) > 0, err
		},
		"RemoveTests as a dry run": func() (bool, error) {
			n, err := db.RemoveTests(ctx, v, false)
			return n > 0, err
		},
	}
}

// ownerWrites has every method that writes rows with an owner.
func ownerWrites(t *testing.T, db *Store, v Vehicle, h history) map[string]func(token string) error {
	now := time.Now()
	out := webWrites(t, db, v, now, h.report, h.entry)
	maps.DeleteFunc(out, func(name string, _ func(string) error) bool { return withoutOwner[name] != "" })
	maps.Copy(out, operatorWrites(t, db, v, now, h.report))
	return out
}

// A new method fails here until it has a case or a reason.
func TestEveryMethodKnowsTheOwner(t *testing.T) {
	db := openDB(t, t.TempDir())
	v, _ := vehicles(t)
	known := maps.Clone(withoutOwner)
	for name := range ownerReads(t, db, v, history{}) {
		known[strings.Fields(name)[0]] = "read"
	}
	for name := range ownerWrites(t, db, v, history{}) {
		known[strings.Fields(name)[0]] = "write"
	}
	for m := range reflect.TypeFor[*Store]().Methods() {
		if known[m.Name] == "" {
			t.Errorf("%s has no case in ownerReads or ownerWrites and no reason in withoutOwner", m.Name)
		}
		delete(known, m.Name)
	}
	if len(known) > 0 {
		t.Error("no methods", slices.Collect(maps.Keys(known)))
	}
}

// oldWrites has the methods that still write in a VIN history: those of the operator.
func oldWrites(t *testing.T, db *Store, v Vehicle, h history) map[string]func(token string) error {
	t.Helper()
	return operatorWrites(t, db, v, time.Now(), h.report)
}

func TestRightOwnerReadsAndWrites(t *testing.T) {
	a, _ := vehicles(t)
	for kind, fill := range map[string]func(*testing.T, *Store) history{
		"vehicle of an account": func(t *testing.T, db *Store) history { return accountHistory(t, db, "first", a) },
		"VIN history":           func(t *testing.T, db *Store) history { return vinHistory(t, db, a) },
	} {
		db := openDB(t, t.TempDir())
		h := fill(t, db)
		for name, read := range ownerReads(t, db, h.v, h) {
			if found, err := read(); !found || err != nil {
				t.Errorf("%s: %s finds nothing: %v", kind, name, err)
			}
		}
		writes := ownerWrites
		if h.v.Owner == "" {
			writes = oldWrites
		}
		for name := range writes(t, db, h.v, h) {
			t.Run(kind+"/"+name, func(t *testing.T) {
				db := openDB(t, t.TempDir())
				h := fill(t, db)
				token := session(t, db, h.v)
				before := state(t, db.db.pool)
				if err := writes(t, db, h.v, h)[name](token); err != nil {
					t.Fatal(err)
				}
				if slices.Equal(state(t, db.db.pool), before) {
					t.Error("changed nothing")
				}
				if err := sameOwners(t.Context(), db.db.pool); err != nil {
					t.Error(err)
				}
			})
		}
	}
}

// Every case has the vehicle of one history, another owner, and a live session of this owner. inSession refuses the web
// writes, so only the writes of the operator reach their statements.
func TestWrongOwnerFindsAndChangesNothing(t *testing.T) {
	db := openDB(t, t.TempDir())
	car, _ := vehicles(t)
	first, second := accountHistory(t, db, "first", car), accountHistory(t, db, "second", car)
	public, unknown := vinHistory(t, db, car), newReportID()
	for name, c := range map[string]struct {
		h     history
		owner string
	}{
		"vehicle of A and owner B":          {first, second.v.Owner},
		"vehicle of A without an owner":     {first, ""},
		"vehicle of A and an unknown owner": {first, unknown},
		"VIN history and owner A":           {public, first.v.Owner},
	} {
		v, token := c.h.v, ""
		v.Owner = c.owner
		if c.owner != unknown {
			token = session(t, db, v)
		}
		before := state(t, db.db.pool)
		for method, read := range ownerReads(t, db, v, c.h) {
			if found, err := read(); found || err != nil && !errors.Is(err, sql.ErrNoRows) {
				t.Errorf("%s: %s found %v: %v", name, method, found, err)
			}
		}
		for method, write := range ownerWrites(t, db, v, c.h) {
			if err := write(token); err == nil && !quiet[method] {
				t.Errorf("%s: %s answered %v", name, method, err)
			}
			if !slices.Equal(state(t, db.db.pool), before) {
				t.Fatalf("%s: %s changed something", name, method)
			}
		}
		err := db.exclusive(t.Context(), v.Key, func(tx *sql.Tx) error {
			return removeReport(t.Context(), tx, v, c.h.report)
		})
		if err != nil || !slices.Equal(state(t, db.db.pool), before) {
			t.Fatalf("%s: removeReport changed something: %v", name, err)
		}
	}
}

// quiet has the methods that delete all rows of a vehicle. Without a row they give no error.
var quiet = map[string]bool{"Forget": true, "RemoveTests": true, "RemovePreference": true}

// The foreign keys accept a new row without an owner for every vehicle.
func TestNewRowsNeedTheOwnerOfTheVehicle(t *testing.T) {
	db := openDB(t, t.TempDir())
	car, _ := vehicles(t)
	h := accountHistory(t, db, "first", car)
	v := h.v
	v.Owner = ""
	token := session(t, db, v)
	put(t, db.db.pool, "DELETE FROM profile_preferences")
	before := state(t, db.db.pool)
	for name, write := range ownerWrites(t, db, v, h) {
		if err := write(token); !quiet[name] && !errors.Is(err, sql.ErrNoRows) && !errors.Is(err, ErrDenied) {
			t.Errorf("%s: %v", name, err)
		}
	}
	wantState(t, db.db.pool, before)
}

// The answer for a known recording must not tell another owner that it exists.
func TestImportFindsOnlyRecordingsOfTheOwner(t *testing.T) {
	db := openDB(t, t.TempDir())
	car, _ := vehicles(t)
	h := accountHistory(t, db, "first", car)
	token, batch := session(t, db, h.v), trips(t, 0)
	for _, known := range []bool{false, true} {
		saved, err := db.Import(t.Context(), token, h.v, time.Now(), batch)
		if err != nil || saved[0].Known != known {
			t.Fatal(saved, err, "want known", known)
		}
	}
	v := h.v
	v.Owner = ""
	if saved, err := db.Import(t.Context(), token, v, time.Now(), batch); !errors.Is(err, ErrDenied) {
		t.Error("another owner got an answer", saved, err)
	}
}

// The foreign keys accept an entry without an owner beside a report with one. Nobody must see or change it.
func TestEntryWithoutTheOwnerOfItsReportIsHidden(t *testing.T) {
	ctx, now := t.Context(), time.Now()
	db := openDB(t, t.TempDir())
	car, _ := vehicles(t)
	h := accountHistory(t, db, "first", car)
	for _, table := range entryTables {
		put(t, db.db.pool, "UPDATE "+table+" SET owner=NULL")
	}
	all := ownerReads(t, db, h.v, h)
	for _, name := range []string{"Confirmed", "Dashboard", "Past with confirmations", "Past with readings",
		"Get with a date"} {
		if found, err := all[name](); found || err != nil {
			t.Errorf("%s found %v: %v", name, found, err)
		}
	}
	token := session(t, db, h.v)
	before := state(t, db.db.pool)
	for name, err := range map[string]error{
		"confirmation": db.Confirm(ctx, token, h.v, now, h.report, entered),
		"reading":      db.SetDashboard(ctx, token, h.v, now, h.report, entered, battery.Dashboard{Start: 80, End: 20}),
		"date":         db.CorrectCapture(ctx, token, h.v, now, h.report, correctedDay),
	} {
		if !errors.Is(err, sql.ErrNoRows) {
			t.Errorf("changed the %s of nobody: %v", name, err)
		}
	}
	if err := db.CorrectCapture(ctx, token, h.v, now, h.report, ""); err != nil {
		t.Error(err)
	}
	wantState(t, db.db.pool, before)
}
