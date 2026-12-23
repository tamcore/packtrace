package battery

import (
	"fmt"
	"regexp"
	"strings"
	"testing"
)

const (
	localDisplay = "Ladezustand Anzeige"
	aliasDisplay = "Displayed charge"
	otherVariant = "synthetic-other"
	midtrip      = "midtrip.csv"

	constantEnergy = "72.00" // constant.csv
)

func resolved(t *testing.T, m Mapping, v Variant) *profile {
	t.Helper()
	p, err := resolve([]Mapping{m}, []Variant{v}, v.Ref)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func defaults(t *testing.T) *profile {
	t.Helper()
	p, err := standard()
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func analyzed(t *testing.T, p *profile, files ...string) Report {
	t.Helper()
	r, err := analyze(files, p)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestVariantsShareMapping(t *testing.T) {
	small, large := variant("synthetic-small", shared()), variant("synthetic-large", shared())
	small.CellGroups, large.CellGroups = new(4), new(8)
	small.Capacities = []Capacity{{50, unitKWh, Usable, synthetic}}
	const src = "Charge: 60 %\nCurrent: 5 A\nOut: 900 kWh\nCell 1: 3.801 V\nCell 2: 3.805 V\nCell 4: 3803 mV"
	a, b := analyzed(t, resolved(t, shared(), small), src), analyzed(t, resolved(t, shared(), large), src)
	if len(a.End.Cells.Values) != 4 || len(b.End.Cells.Values) != 8 || a.End.Cells.Count != 3 || b.End.Cells.Count != 3 {
		t.Fatalf("%+v %+v", a.End.Cells, b.End.Cells)
	}
	if a.End.Discharge != "-900.00" || a.End.Discharge != b.End.Discharge || a.End.Display != b.End.Display {
		t.Fatalf("%+v %+v", a.End, b.End)
	}
	unknown := analyzed(t, resolved(t, shared(), variant("synthetic-unknown", shared())), "Charge: 60 %")
	if len(unknown.End.Cells.Values) != 0 || len(unknown.End.Temps.Values) != 0 {
		t.Fatal("unknown variant inherited channel counts")
	}
}

// opposite counts discharge up and charge down, reverses the first current only and has no label prefix.
func opposite() Mapping {
	kwh, amps := []string{unitKWh}, []string{unitA}
	return Mapping{Ref: Ref{"synthetic-opposite", 3}, Sources: []Source{
		{Signal: SoCDisplay, Labels: []string{localDisplay, aliasDisplay}, Units: []string{unitPercent}, Max: 100},
		{Signal: PackVoltage, Labels: []string{"Spannung"}, Units: []string{unitV}, Min: 100, Max: 900},
		{Signal: PackCurrent, Labels: []string{"Strom"}, Units: amps, Sign: Opposite, Min: -900, Max: 900},
		{Signal: SecondCurrent, Labels: []string{"Strom 2"}, Units: amps, Sign: Same, Min: -900, Max: 900},
		{Signal: ChargedEnergy, Labels: []string{"Geladen"}, Units: kwh, Sign: Opposite, Max: 1e6},
		{Signal: DischargedEnergy, Labels: []string{"Entladen"}, Units: kwh, Sign: Opposite, Min: -1e6},
		{Signal: Odometer, Labels: []string{"Kilometerstand"}, Units: []string{unitKm}, Max: 1e6},
	}}
}

var signedRow = regexp.MustCompile(`(Entladen|Geladen|Strom)(;|: )(-?)(\d)`)

// translate rewrites a fixture of the default mapping into the labels and signs of opposite.
func translate(src string) string {
	src = strings.NewReplacer(display, localDisplay, voltage, "Spannung", current, "Strom",
		charged, "Geladen", discharged, "Entladen", distance, "Kilometerstand").Replace(src)
	return signedRow.ReplaceAllStringFunc(src, func(s string) string {
		m := signedRow.FindStringSubmatch(s)
		if m[3] == "" {
			return m[1] + m[2] + "-" + m[4]
		}
		return m[1] + m[2] + m[4]
	})
}

func figures(r Report) string {
	s := fmt.Sprint(r.Kind, r.Energy, r.Projected, r.Drawn, r.Returned, shape(r), r.End.Discharge, r.End.Charge)
	if r.Check != nil {
		s += fmt.Sprintf(" %+v", *r.Check)
	}
	return s
}

func TestOppositeSignsGiveSameResults(t *testing.T) {
	v := variant(otherVariant, opposite())
	v.Capacities = []Capacity{{77, unitKWh, Net, synthetic}} // a projection needs a pack size
	p := resolved(t, opposite(), v)
	for _, names := range [][]string{{constantFile}, {"gaps.csv"}, {"regen.csv"}, {midtrip}, {"reset.csv"},
		{"async.csv"}, {"edges.csv"}, {"drive.csv"}, {"start.txt", "end.txt"}} {
		var raw, other []string
		for _, n := range names {
			raw, other = append(raw, sample(t, n)), append(other, translate(sample(t, n)))
		}
		want, err := Analyze(raw)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = Analyze(other); err == nil {
			t.Fatalf("%v: the default mapping accepted an unrelated export", names)
		}
		if got := figures(analyzed(t, p, other...)); got != figures(want) {
			t.Errorf("%v:\n got %s\nwant %s", names, got, figures(want))
		}
	}
}

// Epochs at offset times cut steps whose power crosses zero. Reversed source signs must give the same split.
func TestStepSplitsWithOppositeSigns(t *testing.T) {
	alternate := func(at int) float64 {
		if at/60%2 == 1 {
			return -10000
		}
		return 40000
	}
	p := resolved(t, opposite(), variant(otherVariant, opposite()))
	for name, src := range map[string]string{
		"offset start":  trace(600, 60, steady, epochsFrom(30, 600), always),
		"zero crossing": trace(630, 60, alternate, []int{30, 90, 150, 210, 270, 330, 390, 450, 510, 570}, always),
		"run change": trace(2400, 30, steady, epochsFrom(15, 2400),
			func(at int) bool { return at < 900 || at >= 1800 }),
	} {
		want, err := record(src, defaults(t))
		if err != nil {
			t.Fatal(name, err)
		}
		got, err := record(translate(src), p)
		if err != nil {
			t.Fatal(name, err)
		}
		if len(got.runs) != len(want.runs) {
			t.Fatalf("%s: %d runs, want %d", name, len(got.runs), len(want.runs))
		}
		for i, u := range got.runs {
			if w := want.runs[i]; u.tally != w.tally || u.mode != w.mode || u.from != w.from || u.to != w.to {
				t.Errorf("%s run %d: %+v want %+v", name, i, u.tally, w.tally)
			}
			near(t, name+" time", u.tally.time, u.to-u.from)
		}
		if in := got.runs[0].tally.in.energy; (in > 0) != (name == "zero crossing") {
			t.Errorf("%s: input %v", name, in)
		}
	}
}

func TestSignsPerCurrentChannel(t *testing.T) {
	p := resolved(t, opposite(), variant(otherVariant, opposite()))
	s, err := snapshot("Strom: -12.5 A\nStrom 2: 12.5 A\nEntladen: 0 kWh", p)
	if err != nil || s.values[PackCurrent] != 12.5 || s.values[SecondCurrent] != 12.5 {
		t.Fatal(s.values, err)
	}
	if got := s.point().Discharge; got != "0.00" {
		t.Fatalf("counter at zero shown as %q", got)
	}
}

func TestMissingChannelsStayMissing(t *testing.T) {
	p := resolved(t, opposite(), variant(otherVariant, opposite()))
	pt := analyzed(t, p, "Spannung: 400 V\nStrom: 9999 A\nKilometerstand: n/a km").End
	if pt.Voltage != "400.00" || !pt.Bad || pt.Display+pt.Maximum+pt.Stored+pt.Distance+pt.Charge+pt.Discharge != "" ||
		pt.SoC != (Channels{}) || pt.Cells.Count+pt.Temps.Count+len(pt.Cells.Values)+len(pt.Temps.Values) != 0 {
		t.Fatalf("%+v", pt)
	}
	pair := []string{"Entladen: 10 kWh\n" + localDisplay + ": 80 %", "Entladen: 30 kWh\n" + localDisplay + ": 50 %"}
	if r, err := analyze(pair, p); err == nil {
		t.Fatalf("missing charge counter became a value: %+v", r)
	}
	src := translate(sample(t, constantFile))
	r := analyzed(t, p, strings.ReplaceAll(src, "Strom", "unmapped"))
	if r.Check.Status != Unavailable || r.Energy != constantEnergy {
		t.Fatalf("%+v", r.Check)
	}
}

func TestAliasesInOneExportRejected(t *testing.T) {
	p := resolved(t, opposite(), variant(otherVariant, opposite()))
	src := translate(sample(t, constantFile))
	if r := analyzed(t, p, strings.ReplaceAll(src, localDisplay, aliasDisplay)); r.Energy != constantEnergy {
		t.Fatalf("%+v", r)
	}
	for _, in := range []string{
		localDisplay + ": 60 %\n" + aliasDisplay + ": 61 %",
		strings.Replace(src, localDisplay, aliasDisplay, 1),
	} {
		if _, err := analyze([]string{in}, p); err == nil {
			t.Error("accepted two source names for one signal")
		}
	}
}

func TestCounterResolutionFollowsUnit(t *testing.T) {
	m := opposite()
	m.Sources[5].Units = []string{unitWh}
	p := resolved(t, m, variant(otherVariant, m))
	src := regexp.MustCompile(`Entladen;(\d+)\.(\d\d);kWh`).
		ReplaceAllString(translate(sample(t, constantFile)), "Entladen;${1}${2}0;Wh")
	near(t, "quantization", analyzed(t, p, src).Check.Output.Quantization, 0.045+0.001)
}
