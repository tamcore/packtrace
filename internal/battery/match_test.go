package battery

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
)

const (
	packLocal  = "synthetic-local"
	namedA     = "Synthetic synthetic-a (all years)"
	noReadings = "no supported battery readings"
	oneSignal  = "Charge: 60 %"
	oneLocal   = localDisplay + ": 60 %"
)

// shelf holds two packs that share labels and one variant with labels of its own.
func shelf() Registry {
	g := packs()
	local := Mapping{Ref: Ref{packLocal, 1}, Sources: []Source{
		{Signal: SoCDisplay, Labels: []string{localDisplay}, Units: []string{unitPercent}, Max: 100},
		{Signal: PackVoltage, Labels: []string{"Spannung"}, Units: []string{unitV}, Min: 100, Max: 900},
	}}
	g.Mappings = append(g.Mappings, local)
	g.Variants = append(g.Variants, variant(packLocal, local))
	return g
}

// scan is a synthetic snapshot of the shared mapping with groups 1 to cells.
func scan(name string, cells int) string {
	var b strings.Builder
	if name != "" {
		fmt.Fprintf(&b, "Selected connection profile:%s\n", name)
	}
	b.WriteString("Charge: 60 %\nCurrent: 5 A\nOut: 900 kWh\n")
	for i := range cells {
		fmt.Fprintf(&b, "Cell %d: 3.8 V\n", i+1)
	}
	return b.String()
}

func matched(t *testing.T, g Registry, files ...string) Match {
	t.Helper()
	m, err := g.Match(files)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func TestDecide(t *testing.T) {
	a, b := &Ref{packA, 1}, &Ref{packB, 1}
	for name, c := range map[string]struct {
		files      []string
		remembered *Ref
		want       string
		how        Provenance
	}{
		"unique":                        {[]string{scan(namedA, 4)}, nil, packA, Detected},
		"unique but not the default":    {[]string{scan(packB, 8)}, nil, packB, Detected},
		"unique in a pair":              {[]string{scan(namedA, 4), scan(namedA, 4)}, nil, packA, Detected},
		"counts without a name":         {[]string{scan("", 4)}, nil, "", ""},
		"name without counts":           {[]string{scan(namedA, 0)}, nil, "", ""},
		"one shared signal":             {[]string{oneSignal}, nil, "", ""},
		"name against counts":           {[]string{scan(namedA, 8)}, nil, "", ""},
		"other labels, not the default": {[]string{oneLocal}, nil, "", ""},
		"remembered settles a tie":      {[]string{scan("", 0)}, b, packB, Confirmed},
		"remembered agrees":             {[]string{scan(namedA, 4)}, a, packA, Confirmed},
		"remembered under another name": {[]string{scan("Something else", 4)}, a, packA, Confirmed},
		"remembered pack too small":     {[]string{scan("", 8)}, a, "", ""},
		"remembered pack was replaced":  {[]string{scan("", 4)}, b, "", ""},
		"remembered reads nothing":      {[]string{oneLocal}, a, "", ""},
		"snapshots end differently":     {[]string{scan("", 2), scan("", 3)}, a, "", ""},
		"snapshots name two profiles":   {[]string{scan(namedA, 4), scan("Other", 4)}, a, "", ""},
	} {
		g := shelf()
		ref, how, ok := g.Decide(matched(t, g, c.files...), c.remembered)
		if ok != (c.want != "") || ok && (ref != Ref{c.want, 1} || how != c.how) {
			t.Errorf("%s: %v %v %v", name, ref, how, ok)
		}
	}
}

func TestTwoEqualPacksTie(t *testing.T) {
	g := packs()
	g.Variants[1].CellGroups, g.Variants[1].Model = new(4), packA
	m := matched(t, g, scan(packA, 4))
	if _, _, ok := g.Decide(m, nil); ok || m.Suggestion() != nil {
		t.Fatal("silently chose one of two equal packs")
	}
	if ref, how, ok := g.Decide(m, &Ref{packB, 1}); !ok || ref.ID != packB || how != Confirmed {
		t.Fatal(ref, how, ok)
	}
}

func TestDetectedVariantBeatsRememberedOne(t *testing.T) {
	g := packs()
	g.Variants[1].CellGroups = new(4)
	b := &Ref{packB, 1}
	for name, c := range map[string]struct {
		src  string
		want bool
	}{
		"counts and name point to the other pack": {scan(namedA, 4), false},
		"counts and name agree":                   {scan(packB, 4), true},
		"name alone":                              {scan(namedA, 0), true},
		"counts alone":                            {scan("", 4), true},
	} {
		if ref, how, ok := g.Decide(matched(t, g, c.src), b); ok != c.want || ok && (ref != *b || how != Confirmed) {
			t.Errorf("%s: %v %v %v", name, ref, how, ok)
		}
	}
}

func TestShippedVariantMatch(t *testing.T) {
	full := sample(t, "snapshot.txt")
	for name, c := range map[string]struct {
		src string
		how Provenance
	}{
		"full snapshot":        {full, Detected},
		"no name":              {strings.Replace(full, "Selected connection profile", "Other", 1), ByDefault},
		"drive signals only":   {sample(t, "start.txt"), ByDefault},
		"recording":            {sample(t, "drive.csv"), ByDefault},
		"last sensor missing":  {strings.Replace(full, "temp point 24:", "temp point:", 1), ByDefault},
		"one other unit":       {strings.Replace(full, "20000 km", "12427 mi", 1), ByDefault},
		"another vehicle name": {strings.Replace(full, "Skoda Enyaq", "Volkswagen ID.4", 1), ""},
		"larger pack":          {full + "\n[8C.BMS] HV Battery cell voltage #108: 3.80 V", ""},
		"larger placeholder":   {full + "\n[8C.BMS] HV Battery cell voltage #108: 0 V", Detected},
	} {
		ref, how, ok := Shipped.Decide(matched(t, Shipped, c.src), nil)
		if ok != (c.how != "") || ok && (ref != defaultVariant || how != c.how) {
			t.Errorf("%s: %v %v %v", name, ref, how, ok)
		}
	}
}

func TestMatchExplains(t *testing.T) {
	m := matched(t, packs(), scan(namedA, 8)+"Cell 9: 3 W")
	if len(m.Fits) != 2 {
		t.Fatalf("%+v", m.Fits)
	}
	text := func(f Fit) string { return strings.Join(slices.Concat(f.For, f.Against), "\n") }
	has(t, text(m.Fits[0]), "Reads 4 battery signals", "only a hint", "up to 8. This pack has 4", "another unit")
	has(t, text(m.Fits[1]), "equal the numbers of this pack", "names another vehicle")
	if m.Suggestion() != nil {
		t.Fatal("contradicting evidence must not give a suggestion", m.Suggestion())
	}
}

func TestMatchErrors(t *testing.T) {
	g := shelf()
	for _, c := range []struct {
		want  string
		files []string
	}{
		{noReadings, []string{"Speed: 30 km"}},
		{noReadings, []string{"Charge: - %\nCurrent: -999999 A"}},
		{noReadings, []string{longHeader + "0;Speed;30;km"}},
		{"end snapshot: no supported", []string{scan("", 4), "Speed: 30 km"}},
		{"“Current” needs A", []string{"Current: 5 hp\nCharge: 60"}},
		{"different packs", []string{scan("", 4), scan("", 8)}},
		{"no common signals", []string{scan("", 0), oneLocal}},
		{"one CSV at a time", []string{scan("", 0), longHeader + "0;Charge;30;%"}},
		{"malformed", []string{longHeader + "0;Charge"}},
		{"SECONDS, PID", []string{"PID;VALUE;UNITS;X\n1;2;3;4"}},
		{"select one export", nil},
	} {
		if _, err := g.Match(c.files); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v", c.want, err)
		}
	}
	pair := []string{sample(t, "rounded.txt"), sample(t, "rounded.txt") + "\n" + cellPrefix + "108: 3.80 V"}
	if _, err := Shipped.Match(pair); err == nil || !strings.Contains(err.Error(), "different packs") {
		t.Error("missing temperatures hide a different pack", err)
	}
	g.Variants[0].Mapping.Version = 9
	if _, err := g.Match([]string{oneSignal}); err == nil {
		t.Error("accepted a broken registry")
	}
}

func TestWideRecordingMatches(t *testing.T) {
	m := matched(t, shelf(), "time;Charge (%);Cell 6 (mV);LATITUDE;\n10:00:00;60;;9;\n10:00:01;;3800;9;\n")
	if m.Snapshot || len(m.Mappings) != 1 || !m.Fits[0].Beyond || m.Fits[1].Beyond {
		t.Fatalf("%+v", m)
	}
}

func TestUnidentifiedProfile(t *testing.T) {
	g := packs()
	p, err := g.Unidentified(shared().Ref)
	if err != nil || p.Check() != nil || p.Capacity != nil || p.Variant != (Ref{}) {
		t.Fatal(p, err)
	}
	r, err := g.Analyze([]string{scan("", 6)}, p)
	if err != nil || len(r.End.Cells.Values) != 6 || !r.End.Cells.Open || len(r.Excess) != 0 {
		t.Fatalf("%+v %v", r, err)
	}
	has(t, p.Line().Text, "without a vehicle profile", "synthetic-shared@1", "unknown")
	for _, files := range [][]string{{scan("", 6), scan("", 6)}, {longHeader + "0;Charge;30;%"}} {
		if _, err = g.Analyze(files, p); !errors.Is(err, ErrNeedsVariant) {
			t.Error(err)
		}
	}
	gone := p
	gone.Mapping.Version = 2
	if _, err = g.Reusable(gone); !errors.Is(err, ErrUnknownProfile) {
		t.Error(err)
	}
	if _, err = g.Unidentified(gone.Mapping); !errors.Is(err, ErrUnknownProfile) {
		t.Error(err)
	}
	if analyzed(t, defaults(t), sample(t, "snapshot.txt")).End.Cells.Open {
		t.Error("the default variant declares its counts")
	}
}

func TestUnidentifiedProfileCheck(t *testing.T) {
	p := Profile{Mapping: shared().Ref, Provenance: Unidentified}
	for _, change := range []func(*Profile){
		func(p *Profile) { p.Variant = Ref{packA, 1} },
		func(p *Profile) { p.Capacity = &Capacity{50, unitKWh, Usable, synthetic} },
		func(p *Profile) { p.Mapping = Ref{} },
	} {
		bad := p
		change(&bad)
		if bad.Check() == nil {
			t.Error("accepted", bad)
		}
	}
}
