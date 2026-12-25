package store

import (
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/tamcore/packtrace/internal/battery"
)

const familyCar = "Family car"

// keeper is a user with a live session.
type keeper struct {
	db        *Store
	id, token string
}

func signedIn(t *testing.T, db *Store, login string) keeper {
	t.Helper()
	a, hash := account(t, db, login, "hash "+login)
	return keeper{db, a.ID, signIn(t, db, a, hash, false, time.Now())}
}

func (p keeper) add(t *testing.T, car Vehicle) Vehicle {
	t.Helper()
	v, err := p.db.AddVehicle(t.Context(), p.token, p.id, car, time.Now())
	if err != nil {
		t.Error(err)
	}
	return v
}

func (p keeper) list(t *testing.T) []Vehicle {
	t.Helper()
	list, err := p.db.Vehicles(t.Context(), p.id)
	if err != nil {
		t.Fatal(err)
	}
	return list
}

// vehicleWrites has the methods that write a vehicle of an account.
func vehicleWrites(t *testing.T, db *Store, now time.Time) map[string]func(string) error {
	t.Helper()
	p := signedIn(t, db, "keeper")
	car, sibling := vehicles(t)
	v := p.add(t, car)
	report := fill(t, db, p.token, v, 1, trips(t, 0)[0]).report
	spare, _ := VehicleFor("TEST0000000020001")
	empty := p.add(t, spare)
	return map[string]func(string) error{
		"RemoveReport":  func(string) error { return db.RemoveReport(t.Context(), p.token, v, now, report) },
		"RemoveVehicle": func(string) error { return db.RemoveVehicle(t.Context(), p.token, empty, now) },
		"NameVehicle":   func(string) error { return db.NameVehicle(t.Context(), p.token, v, now, familyCar) },
		"AddVehicle": func(string) error {
			_, err := db.AddVehicle(t.Context(), p.token, p.id, sibling, now)
			return err
		},
	}
}

func TestVINFindsOnlyTheOwnVehicle(t *testing.T) {
	db := openDB(t, t.TempDir())
	one, two, three := signedIn(t, db, ownLogin), signedIn(t, db, otherLogin), signedIn(t, db, "third")
	car, sibling := vehicles(t)
	for account, want := range map[string]Vehicle{one.id: one.add(t, car), two.id: two.add(t, car)} {
		if got, err := db.VehicleByVIN(t.Context(), account, car); err != nil || got != want {
			t.Errorf("got %+v, %v, want %+v", got, err, want)
		}
	}
	for name, find := range map[string]struct {
		account string
		car     Vehicle
	}{"another VIN": {one.id, sibling}, "no VIN": {one.id, Vehicle{}}, "without a vehicle": {three.id, car},
		"no account": {"", car}} {
		if got, err := db.VehicleByVIN(t.Context(), find.account, find.car); !errors.Is(err, sql.ErrNoRows) {
			t.Errorf("%s: %+v, %v", name, got, err)
		}
	}
}

func numbers(list []Vehicle) []int {
	out := make([]int, len(list))
	for i, v := range list {
		out[i] = v.Number
	}
	return out
}

func TestVehicleIsCreatedOnceForEachAccount(t *testing.T) {
	db := openDB(t, t.TempDir())
	one, two := signedIn(t, db, ownLogin), signedIn(t, db, otherLogin)
	car, sibling := vehicles(t)
	mine := one.add(t, car)
	want := Vehicle{Key: mine.Key, Suffix: car.Suffix, Owner: one.id, Number: 1}
	if mine != want || checkRandomID(mine.Key) != nil {
		t.Errorf("got %+v, want %+v", mine, want)
	}
	if again := one.add(t, car); again != mine {
		t.Errorf("the same VIN gave %+v", again)
	}
	other := one.add(t, sibling)
	if other.Number != 2 || other.Suffix != mine.Suffix || other.Key == mine.Key {
		t.Errorf("the second vehicle is %+v", other)
	}
	if theirs := two.add(t, car); theirs.Number != 1 || theirs.Key == mine.Key || theirs.Owner != two.id {
		t.Errorf("the same VIN of another account is %+v", theirs)
	}
	if got := one.list(t); !slices.Equal(got, []Vehicle{mine, other}) {
		t.Errorf("the account has %+v", got)
	}
	if n := rowCount(t, db, "vehicles"); n != 3 {
		t.Error(n, "rows")
	}
	if _, err := db.AddVehicle(t.Context(), one.token, one.id, Vehicle{}, time.Now()); err == nil {
		t.Error("added a vehicle without a VIN")
	}
}

func TestNumberOfARemovedVehicleNeverComesBack(t *testing.T) {
	ctx, dir := t.Context(), t.TempDir()
	p := signedIn(t, openDB(t, dir), ownLogin)
	car, sibling := vehicles(t)
	p.add(t, car)
	reuse := func(step string, number int) {
		t.Helper()
		last := p.add(t, sibling)
		if got := numbers(p.list(t)); !slices.Equal(got, []int{1, number}) {
			t.Errorf("%s: numbers %v", step, got)
		}
		put(t, p.db.db.pool, "DELETE FROM vehicles WHERE id=?", last.Key)
	}
	reuse("first", 2)
	reuse("after the removal", 3)
	p.db = openDB(t, dir)
	reuse("after a restart", 4)
	if !onLite(p.db.db.pool) {
		return
	}
	file := filepath.Join(t.TempDir(), "backup.db")
	if _, err := p.db.Backup(ctx, file); err != nil {
		t.Fatal(err)
	}
	if _, err := p.db.Restore(ctx, file); err != nil {
		t.Fatal(err)
	}
	p.token = openSession(t, p.db, p.id, time.Now().Add(time.Hour))
	reuse("after a restore", 5)
}

func TestSimultaneousVehiclesGetTheirOwnNumbers(t *testing.T) {
	one, two := servers(t)
	p := signedIn(t, one, ownLogin)
	q := keeper{two, p.id, p.token}
	want := make([]int, 0, 2*rounds)
	for i := range rounds {
		first, _ := VehicleFor(fmt.Sprintf("TEST%013d", 2*i))
		second, _ := VehicleFor(fmt.Sprintf("TEST%013d", 2*i+1))
		var a, b Vehicle
		together(func() { p.add(t, first) }, func() { a = q.add(t, second) }, func() { b = p.add(t, second) })
		if a != b {
			t.Fatalf("one VIN has two vehicles: %+v %+v", a, b)
		}
		want = append(want, 2*i+1, 2*i+2)
	}
	if got := numbers(p.list(t)); !slices.Equal(got, want) {
		t.Errorf("numbers %v", got)
	}
}

// leave takes the owner from all rows, as the deletion of an account does.
func leave(t *testing.T, db *Store, account string) {
	t.Helper()
	err := db.exclusive(t.Context(), everything, func(tx *sql.Tx) error {
		for _, table := range append([]string{"vehicles"}, replacedTables...) {
			if _, err := tx.ExecContext(t.Context(), "UPDATE "+table+" SET owner=NULL WHERE owner=?", account); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestOnlyTheOwnerFindsItsVehicle(t *testing.T) {
	ctx, db := t.Context(), openDB(t, t.TempDir())
	car, _ := vehicles(t)
	h, other := accountHistory(t, db, "first", car), accountHistory(t, db, "second", car)
	formerly := accountHistory(t, db, "former", car)
	leave(t, db, formerly.v.Owner)
	foreign := map[string]history{fromAccount: other, "a former account": formerly, "a VIN": vinHistory(t, db, car)}
	want := h.v
	want.Number = 1
	for name, find := range map[string]func(account string, h history) (Vehicle, error){
		"ID":     func(account string, h history) (Vehicle, error) { return db.VehicleByID(ctx, account, h.v.Key) },
		"report": func(account string, h history) (Vehicle, error) { return db.VehicleOfReport(ctx, account, h.report) },
		"test":   func(account string, h history) (Vehicle, error) { return db.VehicleOfTest(ctx, account, h.entry) },
	} {
		if got, err := find(h.v.Owner, h); err != nil || got != want {
			t.Errorf("by %s: %+v, %v, want %+v", name, got, err, want)
		}
		for _, account := range []string{h.v.Owner, "", newReportID()} {
			for of, h := range foreign {
				if got, err := find(account, h); !errors.Is(err, sql.ErrNoRows) || got != (Vehicle{}) {
					t.Errorf("account %q finds the vehicle of %s by its %s: %+v, %v", account, of, name, got, err)
				}
			}
		}
		for _, id := range append(otherForms(h.report), strings.ToUpper(h.v.Key), h.v.Key+"0", "\x00", "\xff", "%") {
			got, err := find(h.v.Owner, history{v: Vehicle{Key: id}, report: id, entry: id})
			if !errors.Is(err, sql.ErrNoRows) {
				t.Errorf("%q as %s: %+v, %v", id, name, got, err)
			}
		}
	}
	for account, n := range map[string]int{h.v.Owner: 1, "": 0, newReportID(): 0} {
		if list, err := db.Vehicles(ctx, account); err != nil || len(list) != n {
			t.Errorf("account %q has %d vehicles, %v", account, len(list), err)
		}
	}
}

func TestNameOfAVehicle(t *testing.T) {
	ctx, db, now := t.Context(), openDB(t, t.TempDir()), time.Now()
	p := signedIn(t, db, ownLogin)
	car, sibling := vehicles(t)
	first, second := p.add(t, car), p.add(t, sibling)
	set := func(v Vehicle, name string) error { return db.NameVehicle(ctx, p.token, v, now, name) }
	if err := errors.Join(set(first, familyCar), set(second, familyCar)); err != nil {
		t.Fatal(err)
	}
	for i, v := range p.list(t) {
		if v.Name != familyCar || v.Number != i+1 {
			t.Errorf("%+v", v)
		}
	}
	if err := set(first, strings.Repeat("x", 81)); err == nil {
		t.Error("accepted 81 characters")
	}
	if err := set(first, ""); err != nil {
		t.Fatal(err)
	}
	second.Name = familyCar
	if got := p.list(t); !slices.Equal(got, []Vehicle{first, second}) {
		t.Errorf("only the first name must be cleared: %+v", got)
	}
	if err := db.NameVehicle(ctx, session(t, db, car), car, now, familyCar); !errors.Is(err, ErrDenied) {
		t.Error("a VIN history has a name", err)
	}
}

// filled is a vehicle with one report of a shared recording and own data.
type filled struct {
	v      Vehicle
	report string
	ref    battery.Ref
	test   battery.IndependentTest
}

// fillOld is fill for a VIN history of an earlier version.
func fillOld(t *testing.T, db *Store, v Vehicle, number int, recording Upload) filled {
	t.Helper()
	f := filled{v, "", battery.Ref{ID: fmt.Sprint("synthetic-", number), Version: 1},
		workshop(fmt.Sprintf("2026-05-0%d", number))}
	var err error
	f.report, err = db.Save(t.Context(), v, time.Now(), recording.Report, recording.Profile, recording.Raw, f.ref.ID)
	if err != nil {
		t.Fatal(err)
	}
	enter(t, db, v, f.test)
	rememberOld(t, db, v, f.ref)
	return f
}

func fill(t *testing.T, db *Store, token string, v Vehicle, number int, recording Upload) filled {
	t.Helper()
	ctx, now := t.Context(), time.Now()
	saved, err := db.Import(ctx, token, v, now, []Upload{recording})
	if err != nil || saved[0].Known {
		t.Fatal(saved, err)
	}
	f := filled{v, saved[0].ID, battery.Ref{ID: fmt.Sprint("synthetic-", number), Version: 1},
		workshop(fmt.Sprintf("2026-05-0%d", number))}
	_, failed := db.AddTest(ctx, token, v, now, f.test)
	if err = errors.Join(failed, db.Rename(ctx, token, v, now, f.report, f.ref.ID),
		db.Remember(ctx, token, v, now, f.ref)); err != nil {
		t.Fatal(err)
	}
	return f
}

// wantOnly checks that the vehicle has its own data and nothing else.
func (f filled) wantOnly(t *testing.T, db *Store, recording Upload, others []filled) {
	t.Helper()
	ctx := t.Context()
	list, total, err := db.Past(ctx, f.v, 9)
	if err != nil || total != 1 || len(list) != 1 || list[0].ID != f.report || list[0].Name != f.ref.ID {
		t.Errorf("%s: %d reports, %v", f.ref.ID, total, err)
	}
	wantTests(t, db, f.v, f.test)
	wantPreference(t, db, f.v, &f.ref)
	if _, files, err := db.Get(ctx, f.v, f.report, true); err != nil || !slices.Equal(files, recording.Raw) {
		t.Errorf("%s lost its file: %v", f.ref.ID, err)
	}
	for _, o := range others {
		if _, _, err := db.Get(ctx, f.v, o.report, false); o != f && !errors.Is(err, sql.ErrNoRows) {
			t.Errorf("%s reads the report of %s: %v", f.ref.ID, o.ref.ID, err)
		}
	}
}

// Two accounts and a VIN history have the same VIN and the same recording.
func TestTwoAccountsWithOneVINStaySeparate(t *testing.T) {
	db := openDB(t, t.TempDir())
	vin, _ := vehicles(t)
	one, two := signedIn(t, db, ownLogin), signedIn(t, db, otherLogin)
	recording := trips(t, 0)[0]
	all := []filled{fill(t, db, one.token, one.add(t, vin), 1, recording),
		fill(t, db, two.token, two.add(t, vin), 2, recording), fillOld(t, db, vin, 3, recording)}
	for _, f := range all {
		f.wantOnly(t, db, recording, all)
	}
	if _, err := db.Remove(t.Context(), all[0].v, all[0].report, ScopeReport, true); err != nil {
		t.Fatal(err)
	}
	for _, f := range all[1:] {
		f.wantOnly(t, db, recording, all)
	}
}
