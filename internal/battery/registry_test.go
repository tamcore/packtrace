package battery

import (
	"maps"
	"strings"
	"testing"
)

const synthetic = "synthetic"

func TestShippedRegistry(t *testing.T) {
	if err := validate(mappings, variants); err != nil {
		t.Fatal(err)
	}
	p, err := standard()
	if err != nil {
		t.Fatal(err)
	}
	if *p.cells != 96 || *p.temps != 24 {
		t.Fatalf("%d groups, %d sensors", *p.cells, *p.temps)
	}
	v := variants[len(variants)-1]
	if len(variants) != 3 || len(mappings) != 3 || v.Ref != defaultVariant || v.Years != nil {
		t.Fatalf("%+v", variants)
	}
	if len(v.Capacities) != 2 {
		t.Fatalf("%+v", v.Capacities)
	}
	for i, want := range []Capacity{{82, unitKWh, Gross, ""}, {77, unitKWh, Net, ""}} {
		got := v.Capacities[i]
		if !strings.Contains(got.Source, "https://") {
			t.Error("no published source", got)
		}
		if got.Source = ""; got != want {
			t.Errorf("%+v", got)
		}
	}
}

func shared() Mapping {
	return Mapping{Ref: Ref{"synthetic-shared", 1}, Sources: []Source{
		{Signal: SoCDisplay, Labels: []string{"Charge"}, Units: []string{unitPercent}, Max: 100},
		{Signal: PackCurrent, Labels: []string{"Current"}, Units: []string{unitA}, Sign: Same, Min: -500, Max: 500},
		{Signal: DischargedEnergy, Labels: []string{"Out"}, Units: []string{unitKWh}, Sign: Opposite, Min: -1e6},
		{Signal: CellVoltage, Labels: []string{"Cell "}, Units: []string{unitV, unitMV}, Min: 1, Max: 5, Channels: 9},
	}}
}

func variant(id string, m Mapping) Variant {
	return Variant{Ref: Ref{id, 1}, Make: "Synthetic", Model: id, Mapping: m.Ref}
}

// complain expects an error that contains the text before the colon of name. Without a colon, it expects none.
func complain(t *testing.T, name string, err error) {
	t.Helper()
	want, _, bad := strings.Cut(name, ": ")
	if !bad {
		want = ""
	}
	if want == "" && err != nil || want != "" && (err == nil || !strings.Contains(err.Error(), want)) {
		t.Errorf("%s: got %v, want %q", name, err, want)
	}
}

func TestValidateMappings(t *testing.T) {
	const current, discharge, cell = 1, 2, 3
	for name, change := range map[string]func(*Mapping){
		"valid":                          func(*Mapping) {},
		"ID: id":                         func(m *Mapping) { m.ID = "Bad ID" },
		"version: version":               func(m *Mapping) { m.Version = 0 },
		"no signals: no sources":         func(m *Mapping) { m.Sources = nil },
		"unknown signal: unknown signal": func(m *Mapping) { m.Sources[0].Signal = 999 },
		"twice: signal twice":            func(m *Mapping) { m.Sources[1] = m.Sources[0] },
		"label: no label":                func(m *Mapping) { m.Sources[0].Labels = nil },
		"label: blank label":             func(m *Mapping) { m.Sources[0].Labels[0] = " " },
		"label: unreachable label":       func(m *Mapping) { m.Sources[0].Labels[0] = "Charge: now" },
		"conflicting: alias conflict":    func(m *Mapping) { m.Sources[0].Labels = []string{"Charge", "Current"} },
		"conflicting: numbered conflict": func(m *Mapping) { m.Sources[0].Labels[0] = "Cell 3" },
		"unit: no unit":                  func(m *Mapping) { m.Sources[0].Units = nil },
		"unit: unknown unit":             func(m *Mapping) { m.Sources[0].Units[0] = "hp" },
		"unit: incompatible unit":        func(m *Mapping) { m.Sources[discharge].Units[0] = unitAh },
		"sign: sign missing":             func(m *Mapping) { m.Sources[current].Sign = "" },
		"sign: sign unverified":          func(m *Mapping) { m.Sources[discharge].Sign = Unverified },
		"sign: sign on percentage":       func(m *Mapping) { m.Sources[0].Sign = Opposite },
		"range: empty range":             func(m *Mapping) { m.Sources[0].Max = 0 },
		"range: range against sign":      func(m *Mapping) { m.Sources[discharge].Max = 10 },
		"displayed charge with a step":   func(m *Mapping) { m.Sources[0].Over = 0.5 },
		"step: step of another signal":   func(m *Mapping) { m.Sources[current].Over = 0.5 },
		"step: negative step":            func(m *Mapping) { m.Sources[0].Over = -0.5 },
		"step: large step":               func(m *Mapping) { m.Sources[0].Over = 5 },
		"channel: channels missing":      func(m *Mapping) { m.Sources[cell].Channels = 0 },
		"channel: channels misplaced":    func(m *Mapping) { m.Sources[0].Channels = 4 },
	} {
		m := shared()
		change(&m)
		complain(t, name, validate([]Mapping{m}, nil))
	}
	complain(t, "twice: same version twice", validate([]Mapping{shared(), shared()}, nil))
	next := shared()
	next.Version = 2
	complain(t, "next version", validate([]Mapping{shared(), next}, nil))
}

func TestValidateVariants(t *testing.T) {
	usable := Capacity{Value: 50, Unit: unitKWh, Kind: Usable, Source: synthetic}
	only := func(c Capacity) func(*Variant) { return func(v *Variant) { v.Capacities = []Capacity{c} } }
	for name, change := range map[string]func(*Variant){
		"unknown optionals": func(*Variant) {},
		"distinct kinds": func(v *Variant) {
			v.Capacities = []Capacity{usable, {55, unitKWh, Gross, synthetic}, {150, unitAh, Nominal, synthetic},
				{52, unitKWh, Net, synthetic}}
		},
		"ID: id":                       func(v *Variant) { v.ID = "" },
		"make: no make":                func(v *Variant) { v.Make = "" },
		"years: years":                 func(v *Variant) { v.Years = &Years{2024, 2021} },
		"mapping: missing mapping":     func(v *Variant) { v.Mapping.Version = 7 },
		"cell groups: zero groups":     func(v *Variant) { v.CellGroups = new(0) },
		"cell groups: too many groups": func(v *Variant) { v.CellGroups = new(10) },
		"temperature: zero sensors":    func(v *Variant) { v.TempSensors = new(0) },
		"unmapped sensors":             func(v *Variant) { v.TempSensors = new(40) },
		"capacity: zero capacity":      only(Capacity{0, unitKWh, Usable, synthetic}),
		"capacity: no source":          only(Capacity{50, unitKWh, Usable, ""}),
		"capacity: no kind":            only(Capacity{50, unitKWh, "", synthetic}),
		"capacity: wrong unit":         only(Capacity{50, unitV, Usable, synthetic}),
		"capacity: same kind twice":    func(v *Variant) { v.Capacities = []Capacity{usable, usable} },
	} {
		v := variant("synthetic-a", shared())
		change(&v)
		complain(t, name, validate([]Mapping{shared()}, []Variant{v}))
	}
	a := variant("synthetic-a", shared())
	complain(t, "twice: same version twice", validate([]Mapping{shared()}, []Variant{a, a}))
	_, err := resolve([]Mapping{shared()}, []Variant{a}, Ref{"synthetic-b", 1})
	complain(t, "synthetic-b@1: unknown variant", err)
}

func TestUnitsNormalize(t *testing.T) {
	src := Mapping{Ref: Ref{"synthetic-units", 1}, Sources: []Source{
		{Signal: MaxEnergy, Labels: []string{"Max"}, Units: []string{unitKWh, unitWh}, Min: 1, Max: 100},
		{Signal: DischargedCharge, Labels: []string{"Out"}, Units: []string{unitAh}, Sign: Opposite, Min: -1e6},
		{Signal: CapacityCharge, Labels: []string{"Capacity"}, Units: []string{unitAh}, Min: 1, Max: 500},
		{Signal: Temperature, Labels: []string{"Temp "}, Units: []string{unitF, unitC}, Min: -60, Max: 100, Channels: 2},
		{Signal: CellVoltage, Labels: []string{"Zelle Nr. "}, Units: []string{unitMV}, Min: 1.5, Max: 5,
			Channels: 12, Digits: 2},
	}}
	p := resolved(t, src, variant("synthetic-units", src))
	s, err := snapshot("Max: 73000 Wh\nOut: 1200 Ah\nCapacity: 150 Ah\nTemp 1: 32 ℉\nTemp 2: 20 ℃\n"+
		"Zelle Nr. 03: 3850 mV\nZelle Nr. 4: 3850 mV\nZelle Nr. 05: 6500 mV", p)
	if err != nil {
		t.Fatal(err)
	}
	want := map[Signal]float64{MaxEnergy: 73, DischargedCharge: -1200, CapacityCharge: 150, Temperature + 1: 0,
		Temperature + 2: 20, CellVoltage + 3: 3.85}
	got := maps.Clone(s.values)
	for key := CellVoltage + 1; key <= Temperature+maxChannels; key++ {
		if v, ok := s.at(key); ok {
			got[key] = v
		}
	}
	if !maps.Equal(got, want) || !s.bad {
		t.Fatalf("%v bad=%v", got, s.bad)
	}
	pt := s.point()
	if pt.Discharge != "" || pt.Maximum != "73.00" || pt.Stored != "" {
		t.Fatalf("Ah must not become kWh: %+v", pt)
	}
	if pt.Cells.Count != 1 || len(pt.Cells.Values) != 3 || pt.Cells.Present[0] || !pt.Temps.Present[0] {
		t.Fatalf("%+v %+v", pt.Cells, pt.Temps)
	}
}
