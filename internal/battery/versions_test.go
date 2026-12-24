package battery

import (
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
)

var (
	enyaqOne, enyaqTwo, enyaqThree    = Ref{enyaq, 1}, Ref{enyaq, 2}, Ref{enyaq, 3}
	labelsOne, labelsTwo, labelsThree = Ref{enyaqEnglish, 1}, Ref{enyaqEnglish, 2}, Ref{enyaqEnglish, 3}
)

const (
	vehicleAhIn  = "[8C.BMS] Total accumulated charge (Ah)"
	vehicleAhOut = "[8C.BMS] Total accumulated discharge (Ah)"
	secondLabel  = "Second current channel"

	inward, outward = "charging", "discharging"
)

// released analyzes files with one released version of the shipped variant.
func released(t *testing.T, want Ref, files ...string) Report {
	t.Helper()
	p, err := Shipped.Apply(want, Confirmed)
	if err != nil {
		t.Fatal(err)
	}
	r, err := Shipped.Analyze(files, p)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// enyaqRide is a synthetic recording with the labels of the vehicle and a second current of opposite sign.
func enyaqRide(amps func(int) float64) string {
	at := epochsFrom(0, 600)
	src := strings.NewReplacer(chargedAh, vehicleAhIn, dischargedAh, vehicleAhOut).Replace(ride(amps, at, at))
	return edited(src, func(at int, label, line string) string {
		if label != current {
			return line
		}
		return line + fmt.Sprintf("%d;%s;%.1f;A\n", at, current2, -amps(at))
	})
}

// recharge is a synthetic external charge: 40 kW into the pack while the odometer stands still.
func recharge() string {
	return edited(enyaqRide(func(int) float64 { return -100 }), func(at int, label, line string) string {
		switch label {
		case display:
			return fmt.Sprintf("%d;%s;%.3f;%%\n", at, label, 60+float64(at)/60)
		case distance:
			return fmt.Sprintf("%d;%s;10000;km\n", at, label)
		}
		return line
	})
}

func wantText(t *testing.T, c Conditions, label, want string) {
	t.Helper()
	if got := lookup(c, label); got != want {
		t.Errorf("%s: got %q, want %q", label, got, want)
	}
}

func TestShippedChargeCheckAndDirections(t *testing.T) {
	both := func(s string) string { return "Start " + s + "; end " + s + vehicle }
	for name, c := range map[string]struct{ src, second, word string }{
		"discharge": {enyaqRide(hundred), "−100", outward},
		"charge":    {recharge(), "100", inward},
	} {
		want := both("100 A, " + c.word)
		for form, in := range layouts(c.src) {
			r := released(t, enyaqTwo, in)
			if r.ChargeCheck == nil || r.ChargeCheck.Status != Consistent || r.Check.Status != Consistent {
				t.Fatalf("%s, %v: %+v %+v", name, form, r.ChargeCheck, r.Check)
			}
			near(t, name, r.ChargeCheck.Output.Integrated+r.ChargeCheck.Input.Integrated, 100*600/3600.0)
			has(t, lines(r.Validation(Profile{})), "Charge cross-check: Consistent")
			for _, sanitized := range []bool{false, true} {
				got := r.Conditions(sanitized)
				wantText(t, got, currentLabel, want)
				wantText(t, got, secondLabel, want)
				if !slices.Contains(got.Notes, directionLimit) {
					t.Errorf("%s: no limit of the evidence in %q", name, got.Notes)
				}
			}
		}
		old := released(t, enyaqOne, c.src)
		if old.ChargeCheck != nil || strings.Contains(lines(old.Validation(Profile{})), "Ah") {
			t.Errorf("%s: a released mapping changed: %+v", name, old.ChargeCheck)
		}
		wantText(t, old.Conditions(false), currentLabel, want)
		wantText(t, old.Conditions(false), secondLabel, both(c.second+" A in the export, direction unknown"))
	}
}

func TestDirectionLimitNeedsDirection(t *testing.T) {
	for name, src := range map[string]string{"rest": current + ": 0 A", "no current": display + ": 60 %"} {
		if n := released(t, enyaqTwo, src).Conditions(false).Notes; slices.Contains(n, directionLimit) {
			t.Errorf("%s: %q", name, n)
		}
	}
}

// Counters that contradict the pack current put the convention in doubt, also for the second channel.
func TestOpposedCountersHideBothDirections(t *testing.T) {
	src := edited(enyaqRide(hundred), func(at int, label, line string) string {
		switch label {
		case current:
			return fmt.Sprintf("%d;%s;-100.0;A\n", at, label)
		case current2:
			return fmt.Sprintf("%d;%s;100.0;A\n", at, label)
		}
		return line
	})
	c := released(t, enyaqTwo, src).Conditions(false)
	const none = " A in the export, direction unknown"
	wantText(t, c, currentLabel, "Start −100"+none+"; end −100"+none+vehicle)
	wantText(t, c, secondLabel, "Start 100"+none+"; end 100"+none+vehicle)
	if slices.Contains(c.Notes, directionLimit) {
		t.Error("a limit without a direction")
	}
}

// Without Ah counters, both versions give the same report except for the sign of the second current.
func TestExportsWithoutChargeCountersStayTheSame(t *testing.T) {
	sources := map[string][]string{
		"no Ah":     {without(enyaqRide(swinging), 0, 600, vehicleAhIn, vehicleAhOut)},
		"snapshots": {sample(t, "start.txt"), sample(t, "end.txt")},
	}
	files, err := os.ReadDir("../../testdata")
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		if f.Name() == "charge.csv" { // has Ah counters
			continue
		}
		if strings.HasSuffix(f.Name(), ".csv") || strings.HasSuffix(f.Name(), ".txt") {
			sources[f.Name()] = []string{sample(t, f.Name())}
		}
	}
	outcome := func(ref Ref, src []string) string {
		p, err := Shipped.Apply(ref, ByDefault)
		if err != nil {
			t.Fatal(err)
		}
		r, err := Shipped.Analyze(src, p)
		data, _ := json.Marshal(r)
		return fmt.Sprint(strings.ReplaceAll(string(data), `,"Sign":"opposite"`, ""), err)
	}
	for name, src := range sources {
		if one, two := outcome(enyaqOne, src), outcome(enyaqTwo, src); one != two {
			t.Errorf("%s:\n%s\n%s", name, one, two)
		}
	}
}

func TestOnlyNewestVersionMatches(t *testing.T) {
	for name, src := range map[string]string{
		"scan": sample(t, "snapshot.txt"), "recording": sample(t, "drive.csv"), "with Ah": enyaqRide(hundred),
	} {
		m := matched(t, Shipped, src)
		if len(m.Fits) != 1 || m.Fits[0].Ref != enyaqThree || !slices.Equal(m.Mappings, []Ref{labelsThree}) {
			t.Errorf("%s: %+v %v", name, m.Fits, m.Mappings)
		}
	}
	if g := Shipped.Current(); len(g.Variants) != 1 || len(g.Mappings) != 1 || len(Shipped.Variants) != 3 {
		t.Errorf("%+v", g)
	}
}

// A variant can stay on an older mapping. That mapping must still read exports.
func TestCurrentKeepsMappingInUse(t *testing.T) {
	g := packs()
	next := shared()
	next.Version = 2
	b := g.Variants[1]
	b.Version, b.Mapping = 2, next.Ref
	g.Mappings, g.Variants = append(g.Mappings, next), append(g.Variants, b)
	now := g.Current()
	if len(now.Mappings) != 2 || len(now.Variants) != 2 || now.Variants[1].Version != 2 {
		t.Fatalf("%+v", now)
	}
}

func TestNewestVersion(t *testing.T) {
	for in, want := range map[Ref]Ref{enyaqOne: enyaqThree, enyaqTwo: enyaqThree, enyaqThree: enyaqThree,
		{enyaqOne.ID, 4}: {enyaqOne.ID, 4}, {packA, 1}: {packA, 1}} {
		if got := Shipped.Newest(in); got != want {
			t.Errorf("%s: %s", in, got)
		}
	}
	if Shipped.Newest(Shipped.Default) != Shipped.Default {
		t.Error("the default variant is outdated")
	}
}

// A confirmation moves to a new version, so every version must describe the same vehicle and pack.
func TestVersionsDescribeOneVehicle(t *testing.T) {
	for name, change := range map[string]func(*Variant){
		"same vehicle":           func(*Variant) {},
		"another vehicle: make":  func(v *Variant) { v.Make = "Other" },
		"another vehicle: model": func(v *Variant) { v.Model = "Other" },
		"another vehicle: pack":  func(v *Variant) { v.Pack = "99 kWh" },
	} {
		a := variant(packA, shared())
		b := a
		b.Version = 2
		change(&b)
		complain(t, name, validate([]Mapping{shared()}, []Variant{a, b}))
	}
}

func TestSavedVersionsStayInUse(t *testing.T) {
	for _, p := range []Profile{
		{Variant: enyaqOne, Mapping: labelsOne, Provenance: Confirmed},
		{Mapping: labelsOne, Provenance: Unidentified},
	} {
		if got, err := Shipped.Reusable(p); err != nil || got != p {
			t.Error(got, err)
		}
	}
	r, err := Shipped.Analyze([]string{enyaqRide(hundred)}, Profile{Mapping: labelsTwo, Provenance: Unidentified})
	if err != nil || r.ChargeCheck == nil || r.ChargeCheck.Status != Withheld {
		t.Fatalf("%+v %v", r.ChargeCheck, err)
	}
	for _, label := range []string{currentLabel, secondLabel} {
		if got := lookup(r.Conditions(false), label); !strings.Contains(got, "direction unknown") {
			t.Error("evidence reached an unknown vehicle", got)
		}
	}
}
