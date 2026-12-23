package battery

import (
	"fmt"
	"strings"
	"testing"
)

const (
	bmsRow         = "%d;" + soc + ";%d;%%\n"
	onlyUnresolved = "[{Discharge unresolved}]"
)

var atEnd = Channels{Display: "10.0", BMS: "24.0"} // of both conflict fixtures

func TestConflictingInterval(t *testing.T) {
	raw := sample(t, "conflict.csv")
	r := analyzeShape(t, raw)
	want := []want{{kindDischarge, Accepted}, {"Idle", Excluded}, {kindDischarge, Unresolved}}
	if got := shape(r); fmt.Sprint(got) != fmt.Sprint(want) || r.Selected != 0 || r.Energy != "7.00" {
		t.Fatalf("%v selected %d, %s kWh", got, r.Selected, r.Energy)
	}
	reconcile(t, raw, r.Intervals)
	has(t, strings.Join(r.Intervals[2].Reasons, " "), "charge channels disagree", "dashboard")
}

func TestSelectConflictingInterval(t *testing.T) {
	r := analyzeShape(t, sample(t, "conflict.csv"))
	got, err := r.Select(2)
	if err != nil {
		t.Fatal(err)
	}
	if !got.Unresolved || got.Kind != kindDischarge || got.Energy != "55.67" || got.Projected != "" || got.Selected != 2 {
		t.Fatalf("%+v", got)
	}
	if got.Start.SoC != (Channels{Display: "90.0", BMS: "87.0"}) || got.End.Display != "" ||
		got.End.SoC != atEnd {
		t.Fatalf("original signals lost: %+v %+v", got.Start.SoC, got.End.SoC)
	}
	if got.Check.Status != Consistent {
		t.Fatalf("the counter check needs no charge channel: %+v", got.Check)
	}
	m, err := got.WithDashboard(Dashboard{Start: 90, End: 12}, Profile{Provenance: Legacy})
	if err != nil || m.Manual.Projected != "71.4" || m.Projected != "" || r.Intervals[2].Result.Manual != nil {
		t.Fatalf("%v %+v", err, m.Manual)
	}
}

// Before segments/4, a recording with only such an interval was rejected.
func TestOnlyConflictingInterval(t *testing.T) {
	r := analyzeShape(t, sample(t, constantFile)+fmt.Sprintf(bmsRow, 6480, 24))
	if r.Algorithm != Algorithm || fmt.Sprint(shape(r)) != onlyUnresolved || r.Selected != -1 ||
		r.Start != nil || r.Projected != "" {
		t.Fatalf("%+v", r)
	}
	has(t, strings.Join(r.Warnings(), " "), "Select an unresolved interval")
	got, err := r.Select(0)
	if err != nil || got.Energy != "72.00" || !got.Unresolved {
		t.Fatalf("%v %+v", err, got)
	}
	if w := strings.Join(got.Warnings(), " "); strings.Contains(w, "other intervals") {
		t.Error(w)
	}
}

// An unresolved window never replaces the confirmation of a doubtful interval.
func TestConflictKeepsConfirmation(t *testing.T) {
	src := strings.TrimSpace(sample(t, "duplicates.csv")) + "\n"
	end := analyzeShape(t, src).Intervals[0].To
	r := analyzeShape(t, src+fmt.Sprintf(bmsRow, int(end), 5))
	if fmt.Sprint(shape(r)) != "[{Discharge ambiguous}]" {
		t.Fatal(shape(r))
	}
	has(t, strings.Join(r.Intervals[0].Reasons, " "), "duplicate", "charge channels disagree")
	if _, err := r.Select(0); err == nil {
		t.Fatal("selected without confirmation")
	}
	r.Intervals[0].Confirmed = true
	if got, err := r.Select(0); err != nil || !got.Unresolved || got.Projected != "" {
		t.Fatalf("%v %+v", err, got)
	}
}

func TestConflictNeverRescuesInterval(t *testing.T) {
	parked := func(drawn float64) string {
		return epochs([]float64{0, 80, 2000, -3000, 1000}, []float64{600, 80, 2000, -3000 - drawn/2, 1000},
			[]float64{1200, 80, 2000, -3000 - drawn, 1000})
	}
	conflicting := func(src string) string {
		return strings.Replace(src, longHeader, longHeader+fmt.Sprintf(bmsRow, 0, 20), 1)
	}
	first := []float64{0, 80, 2000, -3000, 1000}
	for name, c := range map[string]struct{ src, want string }{
		"parked":           {parked(0.2), "No recorded motion. The charge channels disagree"},
		"counter too high": {epochs(first, []float64{600, 70, 2000, -3096, 1010}), "energy"},
		"counter reset":    {epochs(first, []float64{600, 70, 2000, -2000, 1010}), "counter reset"},
	} {
		_, err := Analyze([]string{conflicting(c.src)})
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if got := shape(analyzeShape(t, conflicting(densify(parked(5))))); fmt.Sprint(got) != onlyUnresolved {
		t.Error("5 kWh drawn while parked is measurable", got)
	}
}
