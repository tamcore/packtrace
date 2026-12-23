package battery

import (
	"fmt"
	"slices"
	"strings"
	"testing"
)

// found returns the number of excluded displayed and BMS readings, which must agree in every layout.
func found(t *testing.T, src string) [2]int {
	t.Helper()
	var out [2]int
	for i, form := range []string{src, widen(src, ","), widen(src, ";")} {
		rec, err := record(form, defaults(t))
		if err != nil {
			t.Fatal(err)
		}
		got := [2]int{len(rec.misreads[0]), len(rec.misreads[1])}
		if i > 0 && got != out {
			t.Fatalf("layouts differ: %v and %v", got, out)
		}
		out = got
	}
	return out
}

// spike has two rounds at a, a wrong one and two at b. Both counters change evenly between the neighbors.
func spike(a, b, in, out float64) []block {
	blocks := make([]block, 5)
	for i := range blocks {
		v, share := a, min(max(float64(i-1)/2, 0), 1)
		if i > 2 {
			v = b
		}
		blocks[i] = block{at: float64(i) * 30, soc: v, bms: v + 2, in: 2000 + in*share, out: 3000 + out*share, odo: 1000}
	}
	return misread(blocks, 2)
}

func TestNeighborsMustFollowNetEnergy(t *testing.T) {
	for name, c := range map[string]struct {
		a, b, in, out float64
		want          int
	}{
		"rise against net output":       {40, 43, 0.6, 3, 0},
		"fall against net input":        {43, 40, 3, 0.6, 0},
		"rise with net input":           {40, 43, 3, 0.6, 1},
		"fall with net output":          {43, 40, 0.6, 3, 1},
		"equal":                         {40, 40, 0, 0, 1},
		"one step up, net input":        {40, 41, 0.1, 0, 1},
		"one step down, net output":     {41, 40, 0, 0.1, 1},
		"one step up, no energy":        {40, 41, 0, 0, 1},
		"one step up, one counter step": {40, 41, 0, 0.01, 1},
		"one step up, net output":       {40, 41, 0, 0.6, 0},
		"one step down, net input":      {41, 40, 0.6, 0, 0},
	} {
		if got := found(t, write(spike(c.a, c.b, c.in, c.out))); got != [2]int{c.want, c.want} {
			t.Errorf("%s: %v", name, got)
		}
	}
}

// The limits of the guide for 77 kWh: 1 point of rounding, 0.15 kWh per point, 1.1 kWh per point plus 3 kWh.
func TestRuledOutLimits(t *testing.T) {
	const fine = 0.01
	for _, c := range []struct {
		a, b, c, in, out, step float64
		want                   bool
	}{
		{40, 30, 40, 1.36, 1.36, fine, false},
		{40, 30, 40, 1.36, 1.3, fine, true},
		{40, 30, 40, 1.3, 1.36, fine, true},
		{40, 50, 40, 1.36, 1.36, fine, false},
		{40, 50, 40, 1.36, 1.3, fine, true},
		{40, 30, 40, 0, 0, 1, true},
		{40, 30, 40, 1, 1, 1, false},
		{40, 5, 44, 0.5, 0, fine, true},
		{40, 5, 44, 0.4, 0, fine, false},
		{44, 5, 40, 0, 0.5, fine, true},
		{44, 5, 40, 0, 0.4, fine, false},
		{40, 5, 44, 7.3, 0, fine, true},
		{40, 5, 44, 7.5, 0, fine, false},
		{40, 5, 40.9, 0, 1, fine, true},
		{40, 5, 41, 0, 1, fine, false},
	} {
		s := suspect{before: reading{value: c.a}, at: reading{value: c.b}, after: reading{value: c.c}}
		if got := s.ruledOut(c.in, c.out, c.step, c.step, limitsPack); got != c.want {
			t.Errorf("%+v: %t", c, got)
		}
	}
}

func TestJumpLimits(t *testing.T) {
	for _, c := range []struct {
		first, middle, last, before, after float64
		want                               bool
	}{
		{40, 30, 40, 600, 600, true}, {40, 50, 40, 600, 600, true},
		{40, 30.1, 40, 60, 60, false}, {40, 30, 39.9, 60, 60, false}, {40, 50, 40.1, 60, 60, false},
		{40, 30, 40, 600.1, 60, false}, {40, 30, 40, 60, 600.1, false}, {20, 40, 60, 60, 60, false},
	} {
		b := reading{at: c.before, value: c.middle}
		if got := jumps(reading{value: c.first}, b, reading{at: c.before + c.after, value: c.last}); got != c.want {
			t.Errorf("%+v: %t", c, got)
		}
	}
}

func TestReadingAboveNeighborsExcluded(t *testing.T) {
	for name, blocks := range map[string][]block{"recharge": charging(), "discharge": driving()} {
		blocks[7].soc, blocks[7].bms = 95, 97
		r := analyzeShape(t, write(blocks))
		if len(r.Misread) != 2 || r.Selected != 0 {
			t.Errorf("%s: %q %+v", name, r.Misread, r.Intervals)
		}
	}
}

// A counter that falls for one round only is a reversal too.
func TestCounterReversalKeepsReading(t *testing.T) {
	for round, want := range map[int]int{29: 0, 30: 0, 31: 0, 40: 1} {
		blocks := quick()
		blocks[round].in -= 5
		if got := found(t, polled(blocks, false, -1, "")); got[0] != want {
			t.Errorf("reversal in round %d: %v", round, got)
		}
	}
}

// Counters that start late or stop early cannot rule anything out.
func TestMissingCountersKeepReading(t *testing.T) {
	for name, c := range map[string]struct {
		hide func(at float64) bool
		want int
	}{
		"all rounds":                    {func(float64) bool { return false }, 1},
		"none before the wrong reading": {func(at float64) bool { return at < 118 }, 0},
		"none after the wrong reading":  {func(at float64) bool { return at > 118 }, 0},
	} {
		var kept []string
		for line := range strings.Lines(polled(quick(), false, -1, "")) {
			f := strings.Split(line, ";")
			if at, ok := decimal(f[0]); !ok || f[1] == display || !c.hide(at) {
				kept = append(kept, line)
			}
		}
		if got := found(t, strings.Join(kept, "")); got[0] != c.want {
			t.Errorf("%s: %v", name, got)
		}
	}
}

// The first reading can use counters up to 5 s later. Counters of a new vehicle are small, so no other limit applies.
func TestFirstCountersAfterFirstReading(t *testing.T) {
	for late, want := range map[string]int{"5.0": 1, "5.1": 0} {
		src := fmt.Sprintf("%s0;%s;40;%%\n", longHeader, display)
		for _, at := range []string{late, "60.2", "90.2"} {
			if at == "60.2" {
				src += fmt.Sprintf("60;%s;5;%%\n", display)
			}
			if at == "90.2" {
				src += fmt.Sprintf("90;%s;40;%%\n", display)
			}
			src += fmt.Sprintf("%s;%s;2;kWh\n%s;%s;-3;kWh\n", at, charged, at, discharged)
		}
		if got := found(t, src); got[0] != want {
			t.Errorf("counters at %s s: %v", late, got)
		}
	}
}

// If a second wrong reading fits as a neighbor, the first one goes and the interval keeps the warning of the second.
func TestTwoDifferentWrongReadingsKeepWarning(t *testing.T) {
	blocks := driving()
	blocks[7].soc, blocks[8].soc = 5, 35
	r := analyzeShape(t, write(blocks))
	if len(r.Misread) > 1 || r.Selected != -1 || !slices.ContainsFunc(r.Intervals[0].Reasons,
		func(s string) bool { return strings.HasPrefix(s, "Displayed charge rebounded") }) {
		t.Fatalf("%q %+v", r.Misread, r.Intervals)
	}
}
