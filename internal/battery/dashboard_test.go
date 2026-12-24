package battery

import (
	"encoding/json"
	"math"
	"strings"
	"testing"
)

// Stored results from older engines lack the new fields and must still decode.
func TestReportJSONCompatible(t *testing.T) {
	var old Report
	legacy := `{"Kind":"Discharge","Start":{"Display":"100.0"},"End":{"Display":"10.0"},"Energy":"64.00"}`
	if err := json.Unmarshal([]byte(legacy), &old); err != nil || old.Check != nil || old.Unresolved ||
		old.Start.SoC != (Channels{}) {
		t.Fatal(old, err)
	}
	r, _ := Analyze([]string{sample(t, constantFile)})
	b, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	var back Report
	if err = json.Unmarshal(b, &back); err != nil || back.Check == nil || back.Check.Status != Consistent {
		t.Fatal(back.Check, err)
	}
}

func conflictPair(t *testing.T) Report {
	t.Helper()
	r, err := Analyze([]string{sample(t, "conflict-start.txt"), sample(t, "conflict-end.txt")})
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestContradictorySoCKeepsSignals(t *testing.T) {
	r := conflictPair(t)
	if !r.Unresolved || r.Kind != kindDischarge || r.Energy != driveEnergy || r.Projected != "" {
		t.Fatalf("%+v", r)
	}
	if r.End.Display != "" || r.End.SoC != atEnd ||
		r.Start.SoC != (Channels{Display: "100.0", BMS: "96.0"}) {
		t.Fatalf("original signals lost: %+v %+v", r.Start.SoC, r.End.SoC)
	}
	w := strings.Join(r.Warnings(), " ")
	if !strings.Contains(w, "dashboard") || strings.Contains(w, "at least 70") {
		t.Fatal(w)
	}
}

func TestDashboardResolvesConflict(t *testing.T) {
	r := conflictPair(t)
	got, err := r.WithDashboard(Dashboard{Start: 100, End: 12}, Profile{Provenance: Legacy})
	if err != nil {
		t.Fatal(err)
	}
	m := got.Manual
	if m == nil || m.Projected != "72.7" || m.Kind != kindDischarge || m.Reason != "" {
		t.Fatalf("%+v", m)
	}
	if got.Projected != "" || r.Manual != nil || got.End.SoC.BMS != "24.0" {
		t.Fatal("manual readings replaced vehicle values", got.Projected, r.Manual)
	}
	if !strings.Contains(strings.Join(got.Warnings(), " "), "entered by the user") {
		t.Fatal(got.Warnings())
	}
}

func TestDashboardBesideDisplayedChannel(t *testing.T) {
	r, err := Analyze([]string{sample(t, "drive.csv")})
	if err != nil {
		t.Fatal(err)
	}
	got, err := r.WithDashboard(Dashboard{Start: 98, End: 12}, Profile{Provenance: Legacy})
	if err != nil || got.Projected != driveProjection || got.Manual.Projected != "74.4" {
		t.Fatalf("%v %+v %+v", err, got, got.Manual)
	}
}

func TestDashboardRejectsInvalid(t *testing.T) {
	r := conflictPair(t)
	for _, d := range []Dashboard{{-1, 10}, {100, 101}, {100.03, 10}, {math.NaN(), 10}, {50, math.Inf(1)}} {
		if _, err := r.WithDashboard(d, Profile{Provenance: Legacy}); err == nil {
			t.Errorf("accepted %+v", d)
		}
	}
	if _, err := (Report{Kind: "Snapshot"}).WithDashboard(Dashboard{90, 10}, Profile{Provenance: Legacy}); err == nil {
		t.Error("snapshot has no endpoints")
	}
	got, err := r.WithDashboard(Dashboard{Start: 100, End: 99.5}, Profile{Provenance: Legacy})
	if err != nil || got.Manual.Reason == "" || got.Manual.Projected != "" {
		t.Fatalf("%v %+v", err, got.Manual)
	}
}

func TestConflictPairStillRejectsBadCounters(t *testing.T) {
	a, b := sample(t, "conflict-start.txt"), sample(t, "conflict-end.txt")
	for _, in := range [][]string{
		{b, a},
		{a, strings.Replace(b, "-1079", "-1000", 1)},
		{a, strings.NewReplacer("-1079", "-1010", "1105", "1100").Replace(b)},
		{a, strings.Replace(b, "6420", "5000", 1)},
		{a, strings.Replace(b, "[8C.BMS] Total accumulated charge (kWh): 1105 kWh\n", "", 1)},
	} {
		if _, err := Analyze(in); err == nil {
			t.Errorf("accepted %q", in[1])
		}
	}
}
