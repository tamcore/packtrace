package battery

import (
	"encoding/json"
	"strings"
	"testing"
)

const (
	windowLabel     = "Energy window"
	projectionLabel = "Full pack projection"
	startFile       = "start.txt"
	endFile         = "end.txt"
	driveEnergy     = "64.00"
	driveProjection = "71.1"
	neverConfirmed  = "No user confirmed"
	noProfile       = "No profile is stored"
)

func unidentified(t *testing.T) Profile {
	t.Helper()
	p, err := Shipped.Unidentified(mappings[0].Ref)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func ofUnknown(t *testing.T, files ...string) Report {
	t.Helper()
	r, err := Shipped.Analyze(files, unidentified(t))
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func everything(r Report, p Profile) string {
	return lines(r.Headline(p)) + strings.Join(r.Summary(p), "\n") + "\n" + lines(r.Validation(p)) +
		strings.Join(r.Warnings(), "\n")
}

func TestUnknownVehicleHasCounterChangesOnly(t *testing.T) {
	p := unidentified(t)
	for energy, files := range map[string][]string{
		driveEnergy: {sample(t, startFile), sample(t, endFile)}, constantEnergy: {sample(t, constantFile)},
	} {
		r := ofUnknown(t, files...)
		if r.Energy != energy || r.Projected != "" || r.Kind != kindDischarge || r.Unmeasured != "" {
			t.Fatalf("%+v", r)
		}
		all := everything(r, p)
		has(t, all, "Net counter change: "+energy+" kWh", "100.0 → 10.0%", "Nobody verified",
			projectionLabel+": Not available", projectionLabel+": Not shown. The vehicle is unknown", "No benchmark")
		for _, bad := range []string{"77", driveProjection, "80.0", "Net pack energy", "pack terminals", "70 percentage"} {
			if strings.Contains(all, bad) {
				t.Errorf("%s: claims %q in\n%s", energy, bad, all)
			}
		}
	}
}

func TestUnknownVehicleHasNoSignedCrossCheck(t *testing.T) {
	r := ofUnknown(t, sample(t, constantFile))
	if r.Check == nil || r.Check.Status != Withheld {
		t.Fatalf("%+v", r.Check)
	}
	has(t, lines(r.Validation(unidentified(t))), "Withheld. Nobody verified the sign of the pack current")
	m := counters(mappings[0], Same)
	g := Registry{Mappings: []Mapping{m}}
	at := epochsFrom(30, 600)
	r, err := g.Analyze([]string{ride(hundred, at, at)}, Profile{Mapping: m.Ref, Provenance: Unidentified})
	if err != nil || r.ChargeCheck == nil || r.ChargeCheck.Status != Withheld {
		t.Fatalf("%+v %v", r.ChargeCheck, err)
	}
}

func TestUnknownPairWithoutEvidenceShowsReadings(t *testing.T) {
	a, b := sample(t, startFile), sample(t, endFile)
	p := unidentified(t)
	for name, c := range map[string]struct{ end, want string }{
		"counter missing":  {strings.Replace(b, charged+": 1105 kWh\n", "", 1), "Both endpoints need"},
		"charge unchanged": {strings.Replace(b, "Display: 10 %", "Display: 100 %", 1), "Inconsistent energy"},
		"counter reversed": {strings.Replace(b, "-1079", "-1000", 1), "counter reversed or reset"},
		"opposite sign":    {strings.Replace(b, "-1079 kWh", "1079 kWh", 1), "Both endpoints need"},
	} {
		r := ofUnknown(t, a, c.end)
		if r.Kind != "Two snapshots" || r.Start == nil || r.Energy+r.Projected != "" || r.Drawn+r.Returned != 0 {
			t.Errorf("%s: %+v", name, r)
		}
		has(t, lineOf(r.Validation(p), windowLabel), "Not measured. ", c.want)
		has(t, lines(r.Headline(p)), "Net counter change: Not available")
		if strings.Contains(everything(r, p), "0.00 kWh") {
			t.Errorf("%s: missing energy became zero", name)
		}
		if _, err := r.WithDashboard(Dashboard{100, 10}, p); err == nil {
			t.Error("dashboard readings need measured energy")
		}
		if _, err := Analyze([]string{a, c.end}); err == nil {
			t.Errorf("%s: accepted for a known vehicle", name)
		}
	}
	noKeys := strings.Replace(strings.Replace(b, "6300", "5000", 1), charged, "Other", 1)
	for _, files := range [][]string{{b, a}, {a, strings.Replace(b, "6300", "5000", 1)}, {a, noKeys}} {
		if _, err := Shipped.Analyze(files, p); err == nil {
			t.Error("accepted snapshots in the wrong order")
		}
	}
}

// paused is a parked recording with one long gap, so it has no measurable interval.
func paused() string {
	var b strings.Builder
	b.WriteString(longHeader)
	for _, at := range []string{"0", "7200"} {
		b.WriteString(at + ";" + display + ";80;%\n" + at + ";" + charged + ";10;kWh\n" + at + ";" + discharged +
			";-10;kWh\n")
	}
	return b.String()
}

func TestUnknownRecordingWithoutEvidenceShowsReadings(t *testing.T) {
	short := longHeader + "0;" + voltage + ";400;V\n9;" + voltage + ";399;V\n"
	glitch := strings.Replace(sample(t, constantFile), discharged+";-1010", discharged+";1010", 1)
	for name, c := range map[string]struct{ in, want string }{
		"few signals": {short, "Record all three signals"}, "one wrong sign": {glitch, "Invalid charge or counter"},
		"pause": {paused(), "paused for"},
	} {
		r := ofUnknown(t, c.in)
		if r.Start != nil || r.Energy+r.Projected != "" || r.Kind != "Recording" || !r.CSV {
			t.Errorf("%s: %+v", name, r)
		}
		has(t, lineOf(r.Validation(unidentified(t)), windowLabel), "Not measured. ", c.want)
		if _, err := Analyze([]string{c.in}); err == nil {
			t.Errorf("%s: accepted for a known vehicle", name)
		}
	}
	if r := ofUnknown(t, short); r.End.Voltage != "399.00" {
		t.Errorf("%+v", r.End)
	}
	if _, err := Shipped.Analyze([]string{longHeader + "0;other;1;V\n"}, unidentified(t)); err == nil {
		t.Error("accepted a recording without readings")
	}
}

func TestDashboardReadingsOfUnknownVehicle(t *testing.T) {
	r, p := ofUnknown(t, sample(t, "conflict-start.txt"), sample(t, "conflict-end.txt")), unidentified(t)
	if !r.Unresolved || r.Energy != driveEnergy {
		t.Fatalf("%+v", r)
	}
	got, err := r.WithDashboard(Dashboard{100, 12}, p)
	if err != nil || got.Manual.Reason != "" || got.Manual.Projected != "" || got.Manual.Kind != kindDischarge {
		t.Fatalf("%+v %v", got.Manual, err)
	}
	if got, err = r.WithDashboard(Dashboard{12, 100}, p); err != nil || got.Manual.Reason == "" {
		t.Fatal("the charge must follow the counters", got.Manual, err)
	}
}

func sizedPack(t *testing.T, kwh float64) (Registry, Profile) {
	t.Helper()
	v := variants[0]
	v.Ref, v.Capacities = Ref{"synthetic-size", 1}, nil
	if kwh > 0 {
		v.Capacities = []Capacity{{kwh, unitKWh, Net, synthetic}}
	}
	g := Registry{Mappings: mappings, Variants: []Variant{v}}
	return g, applied(t, g, "synthetic-size", Confirmed)
}

func TestPlausibilityFollowsTheProfile(t *testing.T) {
	a, b := sample(t, startFile), sample(t, endFile)
	large := strings.Replace(b, "-1079", "-1145", 1)
	for _, c := range []struct {
		size                 float64
		end, want, projected string
	}{{77, b, driveEnergy, driveProjection}, {40, b, "", ""}, {77, large, "", ""}, {150, large, "130.00", "144.4"},
		{0, large, "130.00", ""}} {
		g, p := sizedPack(t, c.size)
		r, err := g.Analyze([]string{a, c.end}, p)
		if (err == nil) != (c.want != "") || r.Energy != c.want || r.Projected != c.projected {
			t.Errorf("%v kWh: %q %q %v", c.size, r.Energy, r.Projected, err)
		}
		if c.size == 0 {
			has(t, lineOf(r.Validation(p), projectionLabel), "Not shown. ", "no new-pack net capacity")
		}
	}
}

func TestDashboardLimitsFollowTheProfile(t *testing.T) {
	r := conflictPair(t)
	_, small := sizedPack(t, 40)
	_, none := sizedPack(t, 0)
	for name, c := range map[string]struct {
		p         Profile
		projected string
		fails     bool
	}{"before profiles": {Profile{Provenance: Legacy}, "72.7", false}, "small": {small, "", true},
		"none": {none, "", false}} {
		got, err := r.WithDashboard(Dashboard{100, 12}, c.p)
		if err != nil || got.Manual.Projected != c.projected || (got.Manual.Reason != "") != c.fails {
			t.Errorf("%s: %+v %v", name, got.Manual, err)
		}
	}
}

func TestOmittedProjectionNamesItsReason(t *testing.T) {
	_, p := sizedPack(t, 77)
	for want, r := range map[string]Report{
		"at least 70 percentage points": {Kind: kindDischarge, Start: &Point{}, Energy: "5.00"},
		"needs a discharge":             {Kind: kindRecharge, Start: &Point{}, Energy: "5.00"},
		"charge channels disagree":      conflictPair(t),
	} {
		has(t, lineOf(r.Validation(p), projectionLabel), "Not shown. ", want)
	}
	if got := lineOf(analyzed(t, defaults(t), sample(t, constantFile)).Validation(p), projectionLabel); got != "" {
		t.Error("a shown projection needs no excuse", got)
	}
}

// A report from before this version has none of the new fields and must not gain them.
func TestOlderReportRendersUnchanged(t *testing.T) {
	const saved = `{"Kind":"Discharge","Start":{"Display":"90.0"},"End":{"Display":"10.0"},"Energy":"60.00",` +
		`"Projected":"75.0","Drawn":61,"Returned":1}`
	var r Report
	if err := json.Unmarshal([]byte(saved), &r); err != nil {
		t.Fatal(err)
	}
	has(t, everything(r, Profile{Provenance: Legacy}), "Net pack energy: 60.00 kWh", "Displayed charge: 90.0 → 10.0%",
		"Full pack projection: 75.0 kWh", "Output 61.00 kWh · Input 1.00 kWh")
	out, err := json.Marshal(r)
	if err != nil || strings.Contains(string(out), "Unmeasured") || strings.Contains(string(out), "Health") {
		t.Errorf("%s %v", out, err)
	}
}
