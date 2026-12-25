package store

import (
	"database/sql"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

// contents returns the report names and the test providers of a page, in its order.
func contents(items []Item) []string {
	out := make([]string, len(items))
	for i, item := range items {
		if item.Report != nil {
			out[i] = item.Report.Name
		} else {
			out[i] = item.Test.Provider
		}
	}
	return out
}

func (p keeper) mine(t *testing.T, vehicle string, page, wantTotal int) []Item {
	t.Helper()
	items, total, err := p.db.Mine(t.Context(), p.id, vehicle, page)
	if err != nil || total != wantTotal {
		t.Fatal(total, "rows, want", wantTotal, err)
	}
	return items
}

// record saves a report for v, and one second later a battery test.
func (p keeper) record(t *testing.T, v Vehicle, name string, at time.Time) string {
	t.Helper()
	r, raw := snapshot(t)
	id, err := p.db.Save(t.Context(), v, at, r, assumed(t), raw, name)
	if err != nil {
		t.Fatal(err)
	}
	test := workshop("2026-05-01")
	test.Provider = "test of " + name
	if _, err = p.db.AddTest(t.Context(), p.token, v, at.Add(time.Second), test); err != nil {
		t.Fatal(err)
	}
	return id
}

func TestMineHasAllVehiclesOfOneAccount(t *testing.T) {
	db := openDB(t, t.TempDir())
	one, two := signedIn(t, db, ownLogin), signedIn(t, db, otherLogin)
	car, sibling := vehicles(t)
	first, second, foreign := one.add(t, car), one.add(t, sibling), two.add(t, car)
	now := time.Now()
	a := one.record(t, first, "a", now.Add(-time.Hour))
	one.record(t, second, "b", now.Add(-time.Minute))
	two.record(t, foreign, "canary", now.Add(-time.Hour))
	seed(t, db, car, now)
	if err := errors.Join(db.NameVehicle(t.Context(), one.token, second, now, familyCar),
		db.CorrectCapture(t.Context(), one.token, first, now, a, correctedDay)); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Remove(t.Context(), first, a, ScopeSources, true); err != nil {
		t.Fatal(err)
	}

	all := one.mine(t, "", 1, 4)
	if got := contents(all); !slices.Equal(got, []string{"test of b", "b", "test of a", "a"}) {
		t.Fatal(got)
	}
	list, err := db.List(t.Context(), first)
	if err != nil {
		t.Fatal(err)
	}
	if got := *all[3].Report; !reflect.DeepEqual(got, list[0]) || !got.Expired || got.Corrected != correctedDay {
		t.Errorf("%+v\nwant\n%+v", got, list[0])
	}
	second.Name = familyCar
	if all[1].Vehicle != second || all[2].Vehicle != first {
		t.Error(all[1].Vehicle, all[2].Vehicle)
	}
	if got := contents(one.mine(t, first.Key, 1, 2)); !slices.Equal(got, []string{"test of a", "a"}) {
		t.Error(got)
	}
	if got := contents(two.mine(t, "", 1, 2)); !slices.Equal(got, []string{"test of canary", "canary"}) {
		t.Error(got)
	}
	one.mine(t, foreign.Key, 1, 0)
	keeper{db: db}.mine(t, "", 1, 0)
	keeper{db: db}.mine(t, first.Key, 1, 0)
	if _, _, err = db.Mine(t.Context(), one.id, "\x00", 1); !errors.Is(err, sql.ErrNoRows) {
		t.Error("malformed vehicle ID", err)
	}
}

func TestMineHasPages(t *testing.T) {
	db := openDB(t, t.TempDir())
	p := signedIn(t, db, ownLogin)
	car, _ := vehicles(t)
	v := p.add(t, car)
	r, raw := snapshot(t)
	at := time.Now()
	for range PageSize {
		if _, err := db.Save(t.Context(), v, at, r, assumed(t), raw, ""); err != nil {
			t.Fatal(err)
		}
	}
	p.mine(t, "", 1, PageSize)
	p.record(t, v, "oldest", at.Add(-time.Hour))
	seen := map[string]bool{}
	for page, want := range map[int]int{1: PageSize, 2: 2, 3: 0} {
		items := p.mine(t, "", page, PageSize+2)
		if len(items) != want {
			t.Errorf("page %d has %d rows, want %d", page, len(items), want)
		}
		for _, item := range items {
			if item.Report != nil {
				seen[item.Report.ID] = true
			}
		}
	}
	if len(seen) != PageSize+1 {
		t.Error(len(seen), "different reports, although most have the same time")
	}
	if last := contents(p.mine(t, "", 2, PageSize+2)); !slices.Equal(last, []string{"test of oldest", "oldest"}) {
		t.Error(last)
	}
}

// Other columns are behind the result and the sources, see TestHistoryReadsOnlyTheIndexOfTheReports.
func TestPageReadsOnlyTheIndexOfTheReports(t *testing.T) {
	sqliteOnly(t)
	db := openDB(t, t.TempDir())
	for _, sel := range []selection{ofAccount("a", ""), ofAccount("a", "v"), ofAll(false), ofAll(true)} {
		plan := strings.Join(planOf(t, db, sel.rows(), append(sel.args, PageSize, 0)...), "\n")
		if !strings.Contains(plan, "x USING COVERING INDEX vehicle_history") {
			t.Error(plan)
		}
	}
}
