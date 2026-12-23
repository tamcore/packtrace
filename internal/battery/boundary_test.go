package battery

import (
	"fmt"
	"math"
	"strings"
	"testing"
)

// trace writes a long-form CSV. Pack power comes from watts(t) at every multiple of every s; key signals
// follow epochs, with the discharge counter matching the linear power between samples.
func trace(end, every int, watts func(int) float64, epochs []int, moving func(int) bool) string {
	var b strings.Builder
	b.WriteString("SECONDS;PID;VALUE;UNITS\n")
	keys, odo := map[int]bool{}, 10000
	for _, e := range epochs {
		keys[e] = true
	}
	for t := 0; t <= end; t++ {
		if keys[t] {
			used := integral(watts, every, 0, float64(t))
			if moving(t) {
				odo++
			}
			fmt.Fprintf(&b, "%d;%s;%.3f;%%\n", t, display, 80-10*float64(t)/float64(end))
			fmt.Fprintf(&b, "%d;%s;500.000000;kWh\n", t, charged)
			fmt.Fprintf(&b, "%d;%s;%.6f;kWh\n", t, discharged, -1000-used)
			fmt.Fprintf(&b, "%d;%s;%d;km\n", t, distance, odo)
		}
		if t%every == 0 {
			fmt.Fprintf(&b, "%d;%s;400.0;V\n%d;%s;%.1f;A\n", t, voltage, t, current, watts(t)/400)
		}
	}
	return b.String()
}

// integral is the trapezoid area of the sampled power in kWh between a and b, interpolating inside a step.
func integral(watts func(int) float64, every int, a, b float64) float64 {
	sum := 0.0
	at := func(t float64) float64 {
		k := int(t) / every * every
		if float64(k) == t {
			return watts(k)
		}
		x := (t - float64(k)) / float64(every)
		return watts(k) + (watts(k+every)-watts(k))*x
	}
	for t := a; t < b; {
		next := math.Min(b, float64((int(t)/every+1)*every))
		sum += (at(t) + at(next)) / 2 * (next - t) / 3.6e6
		t = next
	}
	return sum
}

func steady(int) float64 { return 40000 }
func always(int) bool    { return true }

func epochsFrom(first, end int) []int {
	const every = 60
	out := []int{first}
	for t := (first/every + 1) * every; t <= end; t += every {
		out = append(out, t)
	}
	return out
}

func TestOffsetStartStaysInsideInterval(t *testing.T) {
	r, err := Analyze([]string{trace(600, 60, steady, epochsFrom(30, 600), always)})
	if err != nil {
		t.Fatal(err)
	}
	c := r.Check
	if c == nil || c.Status != Consistent {
		t.Fatalf("%+v", c)
	}
	near(t, "integrated", c.Output.Integrated, 40*570/3600.0)
	if math.Abs(c.Output.Counter-40*570/3600.0) > 1e-5 {
		t.Errorf("counter %v", c.Output.Counter)
	}
	near(t, "coverage", c.Coverage, 100)
	near(t, "extrapolation", c.Output.Extrapolation, 0)
}

func TestStepStraddlesBoundary(t *testing.T) {
	r := recorder{runs: []run{{mode: modeDrive}, {mode: modeCharge}}}
	r.sample(0, 40, 0)
	r.attribute(30, 0)
	r.sample(60, -40, 0)
	r.attribute(60, 1)
	drive, charge := r.runs[0].tally, r.runs[1].tally
	near(t, "drive out", drive.out.energy, 40*30/2/3600.0)
	near(t, "drive in", drive.in.energy, 0)
	near(t, "charge out", charge.out.energy, 0)
	near(t, "charge in", charge.in.energy, 40*30/2/3600.0)
	near(t, "drive time", drive.time, 30)
	near(t, "charge time", charge.time, 30)
}

func TestBoundaryAndZeroCrossing(t *testing.T) {
	r := recorder{runs: make([]run, 2)}
	r.sample(0, 40, 0.01)
	r.attribute(20, 0)
	r.sample(60, -20, 0.01)
	r.attribute(60, 1)
	a, b := r.runs[0].tally, r.runs[1].tally
	at20 := 40 - 60*20/60.0
	near(t, "first out", a.out.energy, (40+at20)/2*20/3600)
	near(t, "second out", b.out.energy, at20/2*20/3600)
	near(t, "second in", b.in.energy, 20.0/2*20/3600)
	spread := 30.0 / 3600 // half of the step's 60 kW change, per second
	near(t, "first spread", a.out.spread, spread*20)
	near(t, "second spread", b.out.spread+b.in.spread, spread*40)
	near(t, "quant", a.out.quant+b.out.quant+b.in.quant, 0.01/60)
}

func TestUnbracketedSpansAreGaps(t *testing.T) {
	src := trace(600, 60, steady, epochsFrom(0, 600), always)
	var kept []string
	for line := range strings.SplitSeq(src, "\n") {
		at := 0
		_, _ = fmt.Sscanf(line, "%d;", &at)
		if (strings.Contains(line, "voltage") || strings.Contains(line, "Current;")) && (at < 120 || at > 480) {
			continue
		}
		kept = append(kept, line)
	}
	r, err := Analyze([]string{strings.Join(kept, "\n")})
	if err != nil {
		t.Fatal(err)
	}
	near(t, "coverage", r.Check.Coverage, 60)
	near(t, "covered energy", r.Check.Output.Integrated-r.Check.Output.Extrapolation, 40*360/3600.0)
}

// Splits at epochs never create or lose energy: all runs together hold the integral between the first and
// last epoch, and no run holds more time than its span.
func TestBoundarySplitConservesEnergy(t *testing.T) {
	watts := func(t int) float64 {
		if t >= 900 && t < 1800 {
			return 1000
		}
		return 40000
	}
	moving := func(t int) bool { return t < 900 || t >= 1800 }
	epochs := epochsFrom(15, 2400)
	rec, err := record(trace(2400, 30, watts, epochs, moving), defaults(t))
	if err != nil {
		t.Fatal(err)
	}
	if len(rec.runs) < 3 {
		t.Fatalf("expected several runs, got %d", len(rec.runs))
	}
	total, time := 0.0, 0.0
	for _, u := range rec.runs {
		if u.tally.time > u.to-u.from+1e-9 {
			t.Fatalf("run %v–%v holds %v s", u.from, u.to, u.tally.time)
		}
		total += u.tally.out.energy - u.tally.in.energy
		time += u.tally.time
	}
	last := float64(epochs[len(epochs)-1])
	near(t, "energy", total, integral(watts, 30, 15, last))
	near(t, "time", time, last-15)
}

func TestNoRunExceedsItsSpan(t *testing.T) {
	sources := make([]string, 0, 7)
	sources = append(sources, alternating(60), trace(600, 60, steady, epochsFrom(30, 600), always))
	for _, name := range []string{"constant.csv", "gaps.csv", "reversed.csv", "drive.csv", "midtrip.csv"} {
		sources = append(sources, sample(t, name))
	}
	for i, src := range sources {
		rec, err := record(src, defaults(t))
		if err != nil {
			t.Fatal(i, err)
		}
		for _, u := range rec.runs {
			if u.tally.time > u.to-u.from+1e-9 {
				t.Errorf("source %d: run %v–%v holds %v s", i, u.from, u.to, u.tally.time)
			}
		}
	}
}
