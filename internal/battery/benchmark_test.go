package battery

import (
	"strings"
	"testing"
)

const benchmarkLabel = "Relative to reference"

func lineOf(ls []Line, label string) string {
	for _, l := range ls {
		if l.Label == label {
			return l.Text
		}
	}
	return ""
}

func usable(kwh float64) Quantity {
	return Quantity{Capacity: Capacity{kwh, unitKWh, Usable, synthetic}, Method: counterProjection,
		Window: displayedWindow}
}

func TestRelateNeedsTheSameQuantity(t *testing.T) {
	const shown = "90.0% of the new-pack value (45.0 of 50.0 kWh usable capacity)"
	keep := func(_, _ *Quantity) {}
	for name, c := range map[string]struct {
		how    Provenance
		change func(measured, reference *Quantity)
		want   string
	}{
		"confirmed":    {Confirmed, keep, shown},
		"by hand":      {ByHand, keep, shown},
		"detected":     {Detected, keep, neverConfirmed},
		"default":      {ByDefault, keep, neverConfirmed},
		"unknown":      {Unidentified, keep, "The vehicle is unknown"},
		"legacy":       {Legacy, keep, noProfile},
		"no marker":    {"", keep, noProfile},
		"other kind":   {Confirmed, func(_, r *Quantity) { r.Kind = Net }, "usable capacity, the reference is net capacity"},
		"other method": {Confirmed, func(_, r *Quantity) { r.Method = "bench" }, "not determined with the same method"},
		"other window": {Confirmed, func(_, r *Quantity) { r.Window = "95 to 5%" }, "do not cover the same charge window"},
		"no method":    {Confirmed, func(m, r *Quantity) { m.Method, r.Method = "", "" }, "same method"},
		"no window":    {Confirmed, func(m, r *Quantity) { m.Window, r.Window = "", "" }, "same charge window"},
		"other unit":   {Confirmed, func(_, r *Quantity) { r.Unit = unitAh }, "different units"},
		"zero":         {Confirmed, func(_, r *Quantity) { r.Value = 0 }, "no usable value"},
		"undocumented": {Confirmed, func(m, r *Quantity) { m.Kind, r.Kind = Undocumented, Undocumented }, "undocumented"},
	} {
		measured, reference := usable(45), usable(50)
		c.change(&measured, &reference)
		got, ok := relate(measured, &reference, c.how)
		if !strings.Contains(got, c.want) || ok != (c.want == shown) || !ok && strings.Contains(got, "%") {
			t.Errorf("%s: %v %q", name, ok, got)
		}
	}
	if got, ok := relate(usable(45), nil, Confirmed); ok || !strings.Contains(got, "no new-pack net capacity") {
		t.Error(got)
	}
}

func TestRelativeFigureStatesItsUncertainty(t *testing.T) {
	const none = "No uncertainty is known"
	for _, c := range []struct {
		measured, reference *float64
		want                string
	}{{nil, nil, none}, {new(2.0), nil, none}, {nil, new(2.0), none}, {new(3.0), new(2.0), "±4.5 percentage points"},
		{new(0.0), new(0.0), "±0.0 percentage points"}} {
		measured, reference := usable(45), usable(50)
		measured.Uncertainty, reference.Uncertainty = c.measured, c.reference
		got, ok := relate(measured, &reference, Confirmed)
		if !ok || !strings.Contains(got, c.want) {
			t.Errorf("%q lacks %q", got, c.want)
		}
	}
}

func shipped(t *testing.T, how Provenance) Profile {
	t.Helper()
	p, err := Shipped.Apply(defaultVariant, how)
	if err != nil || p.Capacity == nil {
		t.Fatal(p, err)
	}
	return p
}

// The mapping is verified and a user confirmed the pack, but nobody knows what the gateway maximum describes.
func TestGatewayMaximumNeverGetsRatio(t *testing.T) {
	r := analyzed(t, defaults(t), sample(t, "rounded.txt"))
	for _, how := range []Provenance{Confirmed, ByHand, Detected} {
		p := shipped(t, how)
		all := everything(r, p)
		has(t, all, "Gateway maximum (vehicle estimate): 73.00 kWh", "Relative to reference: No benchmark",
			"estimate by the vehicle",
			"undocumented", "not a certified state of health")
		for _, bad := range []string{"77", "94.8", "% of", "State of health reported"} {
			if strings.Contains(all, bad) {
				t.Errorf("%s: shows %q in\n%s", how, bad, all)
			}
		}
	}
}

func TestBenchmarkNamesItsReason(t *testing.T) {
	drive := analyzed(t, defaults(t), sample(t, constantFile))
	for want, p := range map[string]Profile{
		neverConfirmed:                  shipped(t, Detected),
		"the reference is net capacity": shipped(t, Confirmed),
		noProfile:                       {Provenance: Legacy},
		"has no new-pack net capacity":  {Provenance: Confirmed},
		"The vehicle is unknown":        {Provenance: Unidentified},
	} {
		got := lineOf(drive.Validation(p), benchmarkLabel)
		has(t, got, "No benchmark. ", want, "not a certified state of health")
		if strings.Contains(got, "%") {
			t.Error(got)
		}
	}
	drive.Projected = ""
	has(t, lineOf(drive.Validation(shipped(t, Confirmed)), benchmarkLabel), "no capacity estimate to compare")
}

// No shipped mapping has this signal.
func TestHealthReportedByTheVehicle(t *testing.T) {
	const label = "State of health reported by the vehicle"
	m := shared()
	m.Sources = append(m.Sources, Source{Signal: HealthBMS, Labels: []string{"Health"}, Units: []string{unitPercent},
		Max: 110})
	v := variant("synthetic-health", m)
	v.Capacities = []Capacity{{50, unitKWh, Net, synthetic}}
	g := Registry{Mappings: []Mapping{m}, Variants: []Variant{v}}
	p := applied(t, g, "synthetic-health", Confirmed)
	r, err := g.Analyze([]string{"Charge: 60 %\nHealth: 91.5 %"}, p)
	if err != nil {
		t.Fatal(err)
	}
	has(t, lineOf(r.Validation(p), label), "91.5%. ", "Packtrace did not calculate or check it")
	if other := lineOf(r.Validation(p), benchmarkLabel) + lines(r.Headline(p)); strings.Contains(other, "91.5") {
		t.Error("mixed with our estimates", other)
	}
	for _, src := range []string{"Charge: 60 %", "Charge: 60 %\nHealth: 255 %"} {
		if r, err = g.Analyze([]string{src}, p); err != nil || lineOf(r.Validation(p), label) != "" || r.End.Health != "" {
			t.Errorf("%q: %+v %v", src, r.End, err)
		}
	}
	for _, m := range Shipped.Mappings {
		for _, s := range m.Sources {
			if s.Signal == HealthBMS {
				t.Error("no export confirms this signal", m.Ref)
			}
		}
	}
}
