package store

import (
	"database/sql"
	"errors"
	"slices"
	"testing"
	"time"
)

// enrich adds a row to every table of entries.
func enrich(t *testing.T, db *Store, token string, v Vehicle, report string) {
	t.Helper()
	writes := webWrites(t, db, v, time.Now(), report, "", "")
	for _, name := range []string{"Confirm", "SetDashboard", "CorrectCapture"} {
		if err := writes[name](token); err != nil {
			t.Fatal(name, err)
		}
	}
}

// A and B have the same VIN and the same recording. The history of the VIN has it too.
func TestRemovedReportIsOnlyThatOfTheOwner(t *testing.T) {
	ctx, db, now := t.Context(), openDB(t, t.TempDir()), time.Now()
	vin, sibling := vehicles(t)
	one, two := signedIn(t, db, ownLogin), signedIn(t, db, otherLogin)
	recording := trips(t, 0)[0]
	mine := fill(t, db, one.token, one.add(t, vin), 1, recording)
	others := []filled{fill(t, db, two.token, two.add(t, vin), 2, recording),
		fill(t, db, session(t, db, vin), vin, 3, recording), fill(t, db, one.token, one.add(t, sibling), 4, recording)}
	second, err := db.Import(ctx, one.token, mine.v, now, trips(t, 1))
	if err != nil {
		t.Fatal(err)
	}
	enrich(t, db, one.token, mine.v, mine.report)
	if err = db.RemoveReport(ctx, one.token, mine.v, now, mine.report); err != nil {
		t.Fatal(err)
	}
	for _, table := range entryTables {
		if n := rowCount(t, db, table); n != 0 {
			t.Error(n, "rows left in", table)
		}
	}
	if list, err := db.List(ctx, mine.v); err != nil || len(list) != 1 || list[0].ID != second[0].ID {
		t.Error("the other report must stay", list, err)
	}
	wantTests(t, db, mine.v, mine.test)
	wantPreference(t, db, mine.v, &mine.ref)
	for _, f := range others {
		f.wantOnly(t, db, recording, append(slices.Clone(others), mine))
	}
	if err = db.RemoveReport(ctx, one.token, mine.v, now, mine.report); !errors.Is(err, sql.ErrNoRows) {
		t.Error("removed twice", err)
	}
	if err = db.RemoveReport(ctx, one.token, mine.v, now, second[0].ID); err != nil {
		t.Fatal(err)
	}
	wantPreference(t, db, mine.v, nil)
	wantTests(t, db, mine.v, mine.test)
	if err = sameOwners(ctx, db.db.pool); err != nil {
		t.Error(err)
	}
}

func TestOnlyTheOwnerRemovesReportsAndVehicles(t *testing.T) {
	ctx, db, now := t.Context(), openDB(t, t.TempDir()), time.Now()
	car, _ := vehicles(t)
	first, second := accountHistory(t, db, "first", car), accountHistory(t, db, "second", car)
	public, empty := vinHistory(t, db, car), signedIn(t, db, "third").add(t, car)
	stranger, free := first.v, first.v
	stranger.Owner, free.Owner, empty.Owner = second.v.Owner, "", second.v.Owner
	before := ownedRows(t, db)
	for name, c := range map[string]struct {
		v      Vehicle
		report string
		want   error
	}{
		"report of A in the vehicle of B": {second.v, first.report, sql.ErrNoRows},
		"vehicle of A and owner B":        {stranger, first.report, ErrDenied},
		"vehicle of A without an owner":   {free, first.report, sql.ErrNoRows},
		"history of a VIN":                {public.v, public.report, sql.ErrNoRows},
		"report of a VIN in a vehicle":    {first.v, public.report, sql.ErrNoRows},
		"malformed ID":                    {first.v, "\x00", sql.ErrNoRows},
	} {
		if err := db.RemoveReport(ctx, session(t, db, c.v), c.v, now, c.report); !errors.Is(err, c.want) {
			t.Errorf("%s: %v", name, err)
		}
		if r, n, err := db.Contents(ctx, c.v); c.want == ErrDenied && r+n != 0 || err != nil {
			t.Errorf("%s: counts %d reports and %d tests, %v", name, r, n, err)
		}
	}
	for name, c := range map[string]struct {
		v    Vehicle
		want error
	}{"of another account": {empty, ErrDenied}, "of a VIN": {public.v, sql.ErrNoRows}} {
		if err := db.RemoveVehicle(ctx, session(t, db, c.v), c.v, now); !errors.Is(err, c.want) {
			t.Errorf("vehicle %s: %v", name, err)
		}
	}
	if !slices.Equal(ownedRows(t, db), before) {
		t.Error("a refused removal changed something")
	}
}

func TestOnlyAnEmptyVehicleIsRemoved(t *testing.T) {
	ctx, db, now := t.Context(), openDB(t, t.TempDir()), time.Now()
	p := signedIn(t, db, ownLogin)
	car, sibling := vehicles(t)
	f, other := fill(t, db, p.token, p.add(t, car), 1, trips(t, 0)[0]), p.add(t, sibling)
	refused := func(reports, tests int) {
		t.Helper()
		if r, n, err := db.Contents(ctx, f.v); err != nil || r != reports || n != tests {
			t.Errorf("%d reports and %d tests, %v", r, n, err)
		}
		before := ownedRows(t, db)
		if err := db.RemoveVehicle(ctx, p.token, f.v, now); !errors.Is(err, ErrFilled) {
			t.Error("removed a vehicle with contents", err)
		}
		if !slices.Equal(ownedRows(t, db), before) {
			t.Error("a refused removal changed something")
		}
	}
	refused(1, 1)
	if err := db.RemoveReport(ctx, p.token, f.v, now, f.report); err != nil {
		t.Fatal(err)
	}
	refused(0, 1)
	tests, err := db.Tests(ctx, f.v)
	if err != nil {
		t.Fatal(err)
	}
	if err = errors.Join(db.RemoveTest(ctx, p.token, f.v, now, tests[0].ID, 1),
		db.Remember(ctx, p.token, f.v, now, f.ref), db.RemoveVehicle(ctx, p.token, f.v, now)); err != nil {
		t.Fatal(err)
	}
	if got := p.list(t); !slices.Equal(got, []Vehicle{other}) || rowCount(t, db, "profile_preferences") != 0 {
		t.Errorf("left %+v", got)
	}
	if err = db.RemoveVehicle(ctx, p.token, f.v, now); err == nil {
		t.Error("removed twice")
	}
	if again := p.add(t, car); again.Number != 3 || again.Key == f.v.Key {
		t.Errorf("the VIN came back as %+v", again)
	}
}

// Either the import wins and the vehicle stays, or the removal wins and nothing is saved.
func TestRemovalAgainstAnImport(t *testing.T) {
	ctx, now := t.Context(), time.Now()
	one, two := servers(t)
	p := signedIn(t, one, ownLogin)
	car, _ := vehicles(t)
	uploads := trips(t, 0)
	for range rounds {
		v := p.add(t, car)
		var removed, failed error
		together(func() { removed = one.RemoveVehicle(ctx, p.token, v, now) },
			func() { _, failed = two.Import(ctx, p.token, v, now, uploads) })
		reports, _, err := one.Contents(ctx, v)
		if err != nil {
			t.Fatal(err)
		}
		if removed == nil && errors.Is(failed, ErrDenied) && reports == 0 && len(p.list(t)) == 0 {
			continue
		}
		if failed != nil || !errors.Is(removed, ErrFilled) || reports != 1 {
			t.Fatalf("removal %v, import %v, %d reports", removed, failed, reports)
		}
		list, err := one.List(ctx, v)
		if err != nil {
			t.Fatal(err)
		}
		if err = errors.Join(one.RemoveReport(ctx, p.token, v, now, list[0].ID),
			one.RemoveVehicle(ctx, p.token, v, now)); err != nil {
			t.Fatal(err)
		}
	}
}
