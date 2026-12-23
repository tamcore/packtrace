package battery

import (
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// packOf returns the shipped mapping with a net capacity in kWh. Zero means a profile without a capacity.
func packOf(t *testing.T, kwh float64) *profile {
	t.Helper()
	g, _ := sizedPack(t, kwh)
	p, err := resolve(g.Mappings, g.Variants, g.Variants[0].Ref)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// anyone reads the shipped mapping for an unknown vehicle.
func anyone(t *testing.T) *profile {
	t.Helper()
	p := *defaults(t)
	p.unknown, p.size = true, 0
	return &p
}

// dip discharges from 50 to 30% and charges back within seven rounds. A point needs 0.1 kWh, as in a 10 kWh pack.
func dip() string {
	blocks := make([]block, 7)
	in, out, last := 100.0, 200.0, 50.0
	for i, v := range []float64{50, 45, 40, 30, 40, 45, 50} {
		in, out = in+max(v-last, 0)/10, out+max(last-v, 0)/10
		blocks[i] = block{at: float64(i) * 60, soc: v, bms: v + 2, in: in, out: out, odo: 1000}
		last = v
	}
	return write(blocks)
}

// A small pack really makes this change with 1 kWh out and 1 kWh in. A 77 kWh pack cannot.
func TestRealChangeOfSmallPackKept(t *testing.T) {
	for name, c := range map[string]struct {
		p    *profile
		want int
	}{"10 kWh": {packOf(t, 10), 0}, "no capacity": {packOf(t, 0), 0}, "nobody knows it": {anyone(t), 0},
		"77 kWh": {packOf(t, 77), 2}} {
		for _, form := range layouts(dip()) {
			raw, err := replay(form, c.p, misreads{})
			if err != nil {
				t.Fatal(err)
			}
			rec, err := record(form, c.p)
			if err != nil {
				t.Fatal(err)
			}
			if got := rec.misreads.lines(); len(got) != c.want {
				t.Errorf("%s: %q", name, got)
			}
			before, _ := summarize(raw.runs, raw.gauges())
			after, _ := summarize(rec.runs, rec.gauges())
			if c.want == 0 && !reflect.DeepEqual(before, after) {
				t.Errorf("%s: %+v, want %+v", name, after.Intervals, before.Intervals)
			}
		}
	}
}

func TestMisreadLimitsFollowTheProfile(t *testing.T) {
	for _, c := range []struct {
		size, a, b, in, out float64
		want                int
	}{
		{77, 40, 40, 1.2, 1.2, 1}, {15.4, 40, 40, 1.2, 1.2, 0}, {15.4, 40, 40, 0, 0, 1},
		{77, 40, 43, 7, 0, 0}, {154, 40, 43, 7, 0, 1}, {15.4, 40, 43, 3, 0, 0},
		{77, 40, 40, 8, 8, 0}, {154, 40, 40, 8, 8, 1},
		{0, 40, 40, 0, 0, 0}, {0, 40, 43, 3, 0, 0},
	} {
		for _, form := range layouts(write(spike(c.a, c.b, c.in, c.out))) {
			rec, err := record(form, packOf(t, c.size))
			if err != nil {
				t.Fatal(err)
			}
			if got := [2]int{len(rec.misreads[0]), len(rec.misreads[1])}; got != [2]int{c.want, c.want} {
				t.Errorf("%+v: %v", c, got)
			}
		}
	}
}

// Without a pack size, nothing proves the reading wrong. The interval keeps its warning and its counters.
func TestUnknownSizeKeepsMisreadCharge(t *testing.T) {
	g, sizeless := sizedPack(t, 0)
	row := Line{kindRecharge, "-" + chargedEnergy}
	src := write(misread(charging(), 7))
	clean := ofUnknown(t, write(charging()))
	for name, c := range map[string]struct {
		g Registry
		p Profile
	}{"nobody knows it": {Shipped, unidentified(t)}, "no capacity": {g, sizeless}} {
		for _, form := range layouts(src) {
			r, err := c.g.Analyze([]string{form}, c.p)
			if err != nil {
				t.Fatal(err)
			}
			if len(r.Misread) != 0 || r.Selected != -1 || r.Energy != "" || r.Intervals[0].Status != Ambiguous ||
				len(r.Warnings()) != 2 || r.Intervals[0].Shown(c.p) != row {
				t.Errorf("%s: %q %+v", name, r.Warnings(), r.Intervals)
			}
			has(t, strings.Join(r.Intervals[0].Reasons, " "), "Displayed charge fell 38 pp.")
		}
	}
	if clean.Energy != chargedEnergy || clean.Intervals[0].Shown(unidentified(t)) != row {
		t.Errorf("control: %+v", clean.Intervals)
	}
}

// A legacy report is recalculated with the 77 kWh of its only possible profile, like the other limits.
func TestKnownPackExcludesMisreadCharge(t *testing.T) {
	for name, p := range map[string]Profile{"detected": shipped(t, Detected), "before profiles": {Provenance: Legacy}} {
		for _, form := range layouts(write(misread(charging(), 7))) {
			r, err := Shipped.Analyze([]string{form}, p)
			if err != nil {
				t.Fatal(err)
			}
			if len(r.Misread) != 2 || len(r.Warnings()) != 3 || r.Energy != chargedEnergy ||
				r.Intervals[0].Status != Accepted || r.Intervals[0].Shown(p) != (Line{kindRecharge, "-" + chargedEnergy}) {
				t.Errorf("%s: %q %+v", name, r.Warnings(), r.Intervals)
			}
		}
	}
}

// Without the wrong reading at its end, the drive would pass the checks. An exclusion must not add its energy.
func TestUnknownVehicleGetsNoEnergyFromExclusion(t *testing.T) {
	p, blocks := unidentified(t), line(60, 40, 1)
	for range 20 {
		k := blocks[len(blocks)-1]
		k.at += 60
		blocks = append(blocks, k)
	}
	end := ofUnknown(t, write(blocks)).Intervals[0].To
	i := slices.IndexFunc(blocks, func(b block) bool { return b.at+0.3 == end })
	if i < 0 {
		t.Fatalf("no round ends the drive at %v", end)
	}
	blocks[i].soc, blocks[i].bms = 95, 97
	for _, form := range layouts(write(blocks)) {
		r := ofUnknown(t, form)
		iv := r.Intervals[0]
		if got := iv.Shown(p); len(r.Misread) != 0 || iv.Result != nil || r.Energy != "" || got.Text != "—" {
			t.Errorf("unknown vehicle: %q %+v", r.Misread, iv)
		}
		known := analyzeShape(t, form)
		if len(known.Misread) != 2 || known.Intervals[0].Status != Accepted || known.Energy != drivenEnergy {
			t.Errorf("known vehicle: %q %+v", known.Misread, known.Intervals)
		}
	}
}

// An invalid key reading still rejects the recording, or leaves only readings of an unknown vehicle.
func TestInvalidKeyReadingBesideMisreadCharge(t *testing.T) {
	blocks := misread(charging(), 7)
	blocks[10].soc = 500
	for _, form := range layouts(write(blocks)) {
		r := ofUnknown(t, form)
		if len(r.Misread) != 0 || len(r.Intervals) != 0 || r.Energy != "" {
			t.Errorf("%q %+v", r.Misread, r.Intervals)
		}
		has(t, r.Unmeasured, "Invalid charge or counter")
		if len(r.Warnings()) != 2 {
			t.Errorf("%q", r.Warnings())
		}
		if _, err := Analyze([]string{form}); err == nil {
			t.Error("accepted for a known vehicle")
		}
	}
}

// chargeThenPark adds 15 minutes at rest to the charge with Ah counters.
func chargeThenPark(t *testing.T) string {
	t.Helper()
	src := strings.TrimSpace(sample(t, "charge.csv")) + "\n"
	for i := range 15 {
		for _, row := range []string{display + ";51.2;%", charged + ";2024.00;kWh", discharged + ";-1800.00;kWh",
			ampsIn + ";5060.00;Ah", ampsOut + ";-4500.00;Ah", distance + ";12000;km", voltage + ";400.0;V", current + ";0.0;A"} {
			src += fmt.Sprintf("%d;%s\n", 2460+60*i, row)
		}
	}
	return src
}

// Both versions of the shipped variant bring the same net capacity. Version 2 also compares the Ah counters.
func TestCrossChecksBesideMisreadCharge(t *testing.T) {
	const want = "consistent, 100% covered"
	verdict := func(c *CrossCheck) string {
		if c == nil {
			return ""
		}
		return fmt.Sprintf("%s, %.0f%% covered", c.Status, c.Coverage)
	}
	clean := chargeThenPark(t)
	for version, ah := range map[int]string{1: "", 2: want} {
		p, err := Shipped.Apply(Ref{enyaq, version}, Detected)
		if err != nil || p.size() != 77 {
			t.Fatal(p, err)
		}
		for at, end := range map[int]float64{1140: 2400, 2400: 2460} {
			for _, form := range layouts(spoil(t, clean, at)) {
				r, err := Shipped.Analyze([]string{form}, p)
				if err != nil {
					t.Fatal(err)
				}
				iv := r.Intervals[0]
				if len(r.Misread) != 1 || iv.Status != Accepted || iv.To != end || r.Energy != "24.00" {
					t.Errorf("version %d, %d s: %q %+v", version, at, r.Misread, iv)
				}
				if verdict(r.Check) != want || verdict(r.ChargeCheck) != ah {
					t.Errorf("version %d, %d s: %+v %+v", version, at, r.Check, r.ChargeCheck)
				}
			}
		}
	}
}

// spoil sets the displayed charge at one time to 5%.
func spoil(t *testing.T, src string, at int) string {
	t.Helper()
	head := fmt.Sprintf("\n%d;%s;", at, display)
	before, after, ok := strings.Cut(src, head)
	_, rest, found := strings.Cut(after, ";")
	if !ok || !found {
		t.Fatal("no charge at", at)
	}
	return before + head + "5.0;" + rest
}
