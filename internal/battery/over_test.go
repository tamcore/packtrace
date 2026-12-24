package battery

import (
	"errors"
	"strings"
	"testing"

	"github.com/tamcore/packtrace/internal/brctest"
)

const (
	aboveFull = "slightly above 100%"
	atFull    = "100.00;%"
	outside   = "not between 0 and 100 %"
)

// full is a short discharge from a full battery. The change without its first three rounds is too small to measure.
func full(first ...float64) []block {
	out := make([]block, 5)
	for i, soc := range []float64{100, 100, 100, 99.4, 98.8} {
		out[i] = block{at: float64(30 * i), soc: soc, bms: 97, in: 2000, out: 3000 + 0.25*float64(i), odo: 1000 + float64(i)}
	}
	for i, soc := range first {
		out[i].soc = soc
	}
	return out
}

// notedOnce expects the note in the warnings only, because the reading neither limits a figure nor is excluded.
func notedOnce(t *testing.T, r Report) {
	t.Helper()
	if n := strings.Count(strings.Join(r.Warnings(), " "), aboveFull); n != 1 {
		t.Fatalf("%d notes in %q", n, r.Warnings())
	}
	for _, f := range r.Quality(Profile{}) {
		if f.Label == "Excluded data" || strings.Contains(f.Text, aboveFull) {
			t.Errorf("%+v", f)
		}
	}
}

func TestChargeSlightlyAboveFull(t *testing.T) {
	want := analyzeShape(t, write(full()))
	if want.Energy != "1.00" || want.Projected != "" || want.Start.Display != "100.0" || want.Over {
		t.Fatalf("%+v", want)
	}
	if _, err := Analyze([]string{write(full()[3:])}); !errors.Is(err, errSmall) {
		t.Fatal("the first rounds must be necessary for the measurement", err)
	}
	for name, first := range map[string][]float64{
		"several at the start": {100.03, 100.03, 100.02}, "nearly one step": {100.39}, "one in the middle": {100, 100.03},
	} {
		src := write(full(first...))
		forms := layouts(src)
		rec := brctest.FromLong(src, midnight)
		forms["native"] = rec.BRC()
		forms["native with positions and a late charge"] = rec.WithLocation().Late(display, 50).BRC()
		for form, in := range forms {
			t.Run(name+" "+form, func(t *testing.T) {
				got := analyzeShape(t, in)
				notedOnce(t, got)
				if strings.HasPrefix(form, "native") {
					got = bare(got)
				}
				got.Over = false
				same(t, got, want)
			})
		}
	}
}

func TestSnapshotSlightlyAboveFull(t *testing.T) {
	start, end := sample(t, "start.txt"), sample(t, "end.txt")
	over := strings.Replace(start, "Display: 100 %", "Display: 100.03 %", 1)
	for name, c := range map[string][2][]string{"single": {{over}, {start}}, "two": {{over, end}, {start, end}}} {
		got, err := Analyze(c[0])
		if err != nil {
			t.Fatal(name, err)
		}
		notedOnce(t, got)
		want, err := Analyze(c[1])
		if err != nil {
			t.Fatal(name, err)
		}
		got.Over = false
		same(t, got, want)
	}
}

func TestRefusedKeyReadingIsNamed(t *testing.T) {
	src := write(full())
	for name, c := range map[string]struct{ old, new, label, reason string }{
		"above by a step": {atFull, "100.45;%", display, outside},
		"clearly above":   {atFull, "142.00;%", display, outside},
		"below zero":      {atFull, "-0.10;%", display, outside},
		"not numeric":     {atFull, "NaN;%", display, "not a number"},
		"another unit":    {atFull, "100.00;km", display, "needs the unit %"},
		"counter":         {"2000.00;kWh", "-7.00;kWh", charged, "not between 0 and 10000000 kWh"},
		"other counter":   {"-3000.00;kWh", "7.00;kWh", discharged, "not between -10000000 and 0 kWh"},
	} {
		bad := strings.Replace(src, c.old, c.new, 1)
		forms := map[string]string{"long": bad}
		if name != "not numeric" { // no sample in a native recording
			forms["native"] = brctest.FromLong(bad, midnight).BRC()
		}
		if name != "another unit" { // another column in the wide layout
			forms["wide"] = widen(bad, ",")
		}
		for form, in := range forms {
			_, err := Analyze([]string{in})
			if !errors.Is(err, errKeyValue) || !strings.Contains(err.Error(), "“"+c.label+"” ") ||
				!strings.Contains(err.Error(), c.reason) || strings.Contains(err.Error(), "142") {
				t.Errorf("%s, %s: %v", name, form, err)
			}
		}
	}
	for _, value := range []string{"100.45", "-0.1", "NaN"} {
		r := analyzeShape(t, display+": "+value+" %\n"+voltage+": 380 V")
		if !r.End.Bad || r.End.Display != "" || r.Over {
			t.Errorf("snapshot with %s: %+v", value, r)
		}
	}
}

// A report recalculates with its stored version, so the older versions must still refuse these readings.
func TestOlderVersionsKeepTheirLimit(t *testing.T) {
	scan, ride := display+": 100.03 %\n"+voltage+": 380 V", write(full(100.03))
	for _, ref := range []Ref{enyaqOne, enyaqTwo} {
		if r := released(t, ref, scan); !r.End.Bad || r.End.Display != "" || r.Over {
			t.Errorf("%s: %+v", ref, r)
		}
		p, err := Shipped.Apply(ref, Confirmed)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = Shipped.Analyze([]string{ride}, p); !errors.Is(err, errKeyValue) {
			t.Error(ref, err)
		}
	}
	old, err := Shipped.Analyze([]string{ride}, Profile{Mapping: labelsTwo, Provenance: Unidentified})
	if err != nil || old.Unmeasured != "Invalid charge or counter reading." || old.Over {
		t.Errorf("%v %+v", err, old)
	}
	now, err := Shipped.Analyze([]string{ride}, Profile{Mapping: labelsThree, Provenance: Unidentified})
	if err != nil || now.Energy != "1.00" {
		t.Fatalf("%v %+v", err, now)
	}
	notedOnce(t, now)
}
