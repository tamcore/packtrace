package server

import (
	"reflect"
	"testing"
	"time"

	"github.com/tamcore/packtrace/internal/battery"
	"github.com/tamcore/packtrace/internal/brctest"
	"github.com/tamcore/packtrace/internal/store"
)

const uncheckedNote = "more than 10,000 possible wrong charge readings"

func crowded() string {
	rec := brctest.Jumps(10_001)
	rec.VIN = testVIN
	return rec.BRC()
}

func TestReportSaysThatChargeReadingsAreUnchecked(t *testing.T) {
	t.Parallel()
	h, db := app(t)
	c := login(t, h, testVIN)
	path := imported(t, h, c, crowded())
	for _, p := range []string{path, path + "/latest"} {
		body := page(t, h, c, p)
		contains(t, body, uncheckedNote, "Confirm and select", battery.Algorithm+"/unchecked")
		lacks(t, body, "excluded as wrongly decoded", "Wrong single charge readings")
		check(t, h, visit(p+"/pdf", c), 200)
		check(t, h, visit(p+"/pdf?sanitized=1", c), 200)
	}
	lacks(t, page(t, h, c, trendPath+"?report="+reportID(path)), "Newer rules exist")
	if e, _ := entry(t, db, path); len(e.Misread) != 1 {
		t.Errorf("%q", e.Misread)
	}
}

// An older version could exclude any number of readings. Its report, confirmation and dashboard readings stay, and the
// recalculated view asks again although the interval has the same bounds.
func TestUncheckedRecalculationTakesNoOldDecision(t *testing.T) {
	h, db := app(t)
	c := login(t, h, testVIN)
	src := crowded()
	r, err := battery.Analyze([]string{src})
	if err != nil {
		t.Fatal(err)
	}
	r.Algorithm, r.Misread = battery.Algorithm, nil
	p, err := battery.Shipped.Apply(battery.Shipped.Default, battery.ByDefault)
	if err != nil {
		t.Fatal(err)
	}
	v, _ := store.VehicleFor(testVIN)
	id, err := db.Save(t.Context(), v, time.Now(), r, p, []string{src}, "")
	if err != nil {
		t.Fatal(err)
	}
	path := "/reports/" + id
	before, _ := entry(t, db, path)
	old := store.Bounds{Algorithm: battery.Algorithm, From: r.Intervals[0].From, To: r.Intervals[0].To}
	if err = db.Confirm(t.Context(), c.Value, v, time.Now(), id, old); err != nil {
		t.Fatal(err)
	}
	if err = db.SetDashboard(t.Context(), c.Value, v, time.Now(), id, old,
		battery.Dashboard{Start: 89, End: 21}); err != nil {
		t.Fatal(err)
	}
	contains(t, page(t, h, c, path+"?interval=0"), "Confirmed by the user", "89.0 → 21.0%")
	lacks(t, page(t, h, c, path), uncheckedNote)
	check(t, h, visit(path+"/latest?interval=0", c), 422)
	latest := page(t, h, c, path+"/latest")
	contains(t, latest, uncheckedNote, "Confirm and select")
	lacks(t, latest, "Confirmed by the user", "89.0 → 21.0%")
	after, raw := entry(t, db, path)
	if !reflect.DeepEqual(before, after) || len(raw) != 1 || raw[0] != src {
		t.Error("the recalculation changed the saved report or its input")
	}
}

func TestNormalReportKeepsItsVersionAndConfirmation(t *testing.T) {
	h, db := app(t)
	c := login(t, h, testVIN)
	path := imported(t, h, c, fixture(t, "duplicates.csv"))
	if e, _ := entry(t, db, path); e.Algorithm != battery.Algorithm {
		t.Error(e.Algorithm)
	}
	check(t, h, confirmForm(c, path+"/intervals", bounds(t, "false")), 303)
	for _, p := range []string{path, path + "/latest"} {
		body := page(t, h, c, p+"?interval=0")
		contains(t, body, "Confirmed by the user")
		lacks(t, body, uncheckedNote, "/unchecked")
	}
}
