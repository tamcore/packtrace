package battery

import (
	"fmt"
	"math"
	"slices"
	"strings"
	"testing"
)

const (
	chargedAh, dischargedAh = "Counter in", "Counter out"
	counterID               = "synthetic-counters"
)

// counters is a synthetic mapping with Ah counters. No shipped mapping has them.
func counters(base Mapping, sign Sign) Mapping {
	in := Source{Signal: ChargedCharge, Labels: []string{chargedAh}, Units: []string{unitAh}, Sign: sign, Max: 1e6}
	out := Source{Signal: DischargedCharge, Labels: []string{dischargedAh}, Units: []string{unitAh}, Sign: sign, Min: -1e6}
	return Mapping{Ref: Ref{counterID, 1}, Sources: append(slices.Clone(base.Sources), in, out)}
}

func counting(t *testing.T) *profile {
	t.Helper()
	m := counters(mappings[0], Same)
	return resolved(t, m, variant(counterID, m))
}

// used sums a linear trace in 1 s midpoints, so it is exact when the current crosses zero at whole seconds.
func used(amps func(int) float64, every, end int) (out, in float64) {
	for s := range end {
		k := s / every * every
		a := amps(k) + (amps(k+every)-amps(k))*(float64(s-k)+0.5)/float64(every)
		out, in = out+max(a, 0)/3600, in+max(-a, 0)/3600
	}
	return out, in
}

// ride writes a 600 s drive at 400 V with exact counters. Key signals follow epochs and Ah counters follow polls.
func ride(amps func(int) float64, epochs, polls []int) string {
	const end, every = 600, 60
	var b strings.Builder
	b.WriteString(longHeader)
	for t := range end + 1 {
		out, in := used(amps, every, t)
		if slices.Contains(polls, t) {
			fmt.Fprintf(&b, "%d;%s;%.4f;Ah\n%d;%s;%.4f;Ah\n", t, chargedAh, 70+in, t, dischargedAh, -90-out)
		}
		if slices.Contains(epochs, t) {
			fmt.Fprintf(&b, "%d;%s;%.3f;%%\n%d;%s;%.6f;kWh\n%d;%s;%.6f;kWh\n%d;%s;%d;km\n", t, display,
				80-float64(t)/60, t, charged, 500+in*0.4, t, discharged, -1000-out*0.4, t, distance, 10000+t)
		}
		if t%every == 0 {
			fmt.Fprintf(&b, "%d;%s;400.0;V\n%d;%s;%.1f;A\n", t, voltage, t, current, amps(t))
		}
	}
	return b.String()
}

func hundred(int) float64 { return 100 }

// swinging alternates between 100 A out and 50 A in, so each step crosses zero after 40 or 20 s.
func swinging(t int) float64 {
	if t/60%2 == 1 {
		return -50
	}
	return 100
}

// edited rewrites or drops the samples of a long recording. An empty result drops the line.
func edited(src string, change func(at int, label, line string) string) string {
	var b strings.Builder
	for line := range strings.Lines(src) {
		at, f := 0, strings.Split(line, ";")
		if _, err := fmt.Sscan(f[0], &at); err == nil {
			line = change(at, f[1], line)
		}
		b.WriteString(line)
	}
	return b.String()
}

func without(src string, from, to int, labels ...string) string {
	return edited(src, func(at int, label, line string) string {
		if at >= from && at <= to && slices.Contains(labels, label) {
			return ""
		}
		return line
	})
}

// resetBetween drops the discharge counter close to zero from one time to another.
func resetBetween(src string, from, to int) string {
	return edited(src, func(at int, label, line string) string {
		if at >= from && at <= to && label == dischargedAh {
			return fmt.Sprintf("%d;%s;-%.4f;Ah\n", at, label, float64(at)/3600)
		}
		return line
	})
}

func TestChargeCheckOffsetStart(t *testing.T) {
	at := epochsFrom(30, 600)
	src := ride(hundred, at, at)
	r := analyzed(t, counting(t), src)
	c := r.ChargeCheck
	if c == nil || c.Status != Consistent {
		t.Fatalf("%+v", c)
	}
	near(t, "integrated", c.Output.Integrated, 100*570/3600.0)
	if math.Abs(c.Output.Counter-100*570/3600.0) > 1e-3 {
		t.Error(c.Output.Counter)
	}
	near(t, "coverage", c.Coverage, 100)
	near(t, "quantization", c.Output.Quantization, 0.05*570/3600+0.0001)
	near(t, "sampling", c.Output.Sampling, 0)
	near(t, "gaps", c.Output.Extrapolation, 0)
	near(t, "calibration", c.Output.Calibration, 0.02*100*570/3600)
	near(t, "input", c.Input.Integrated, 0)
	has(t, lines(r.Validation(Profile{})), "Charge cross-check: Consistent. Output: counter 15.83 Ah, I·t 15.83 Ah ±")
	plain := analyzeShape(t, src)
	if plain.ChargeCheck != nil || strings.Contains(lines(plain.Validation(Profile{})), "Ah") {
		t.Fatal("a mapping without Ah counters must not mention them")
	}
	if r.ChargeCheck = nil; figures(r) != figures(plain) {
		t.Fatalf("Ah counters changed the kWh figures:\n%s\n%s", figures(r), figures(plain))
	}
}

func TestChargeCheckSeparatesRegeneration(t *testing.T) {
	at := epochsFrom(0, 600)
	r := analyzed(t, counting(t), ride(swinging, at, at))
	c := r.ChargeCheck
	if c == nil || c.Status != Consistent || r.Check.Status != Consistent {
		t.Fatalf("%+v %+v", c, r.Check)
	}
	near(t, "output", c.Output.Integrated, 10*100*40/2/3600.0)
	near(t, "input", c.Input.Integrated, 10*50*20/2/3600.0)
	if c.Input.Counter < 1 || c.Output.Sampling <= 0 || c.Input.Sampling <= 0 {
		t.Fatalf("%+v", c)
	}
}

func TestChargeCheckVerdicts(t *testing.T) {
	const noReading, late, restart, amps = "no reading", "more than 30 s", "counter reset or", ";100.0;A"
	at := epochsFrom(0, 600)
	src := ride(hundred, at, at)
	for name, c := range map[string]struct{ src, status, reason string }{
		"unchanged":         {src, Consistent, ""},
		"wrong current":     {strings.ReplaceAll(src, amps, ";90.0;A"), Inconsistent, "discharge counter"},
		"reversed current":  {strings.ReplaceAll(src, amps, ";-100.0;A"), Withheld, "sign"},
		"sparse":            {without(src, 241, 600, voltage, current), Withheld, "Current covers only 40%"},
		"no voltage":        {without(src, 0, 600, voltage), Consistent, ""},
		"no current":        {without(src, 0, 600, current), Unavailable, "No pack current"},
		"no output counter": {without(src, 0, 600, dischargedAh), Unavailable, noReading},
		"late counter":      {without(src, 0, 60, chargedAh), Unavailable, noReading},
		"stopped counter":   {without(src, 541, 600, dischargedAh), Withheld, late},
		"invalid counter": {without(src, 600, 600, dischargedAh) + "600;" + dischargedAh + ";NaN;Ah\n",
			Withheld, late},
		"kept reset":      {resetBetween(src, 300, 600), Withheld, restart},
		"recovered reset": {resetBetween(src, 300, 300), Withheld, restart},
		"final reset":     {resetBetween(src, 600, 600), Withheld, restart},
	} {
		r := analyzed(t, counting(t), c.src)
		got := r.ChargeCheck
		if got == nil || got.Status != c.status || !strings.Contains(strings.Join(got.Reasons, " "), c.reason) {
			t.Errorf("%s: %+v", name, got)
			continue
		}
		if r.Intervals[0].Status != Accepted || r.Energy != "6.67" {
			t.Errorf("%s changed the interval: %s %s", name, r.Intervals[0].Status, r.Energy)
		}
		if got.Status == Unavailable && got.Output != (Comparison{}) {
			t.Errorf("%s: a missing value became a figure: %+v", name, got)
		}
	}
}

// A reset before the first or after the last epoch belongs to no interval and must not add a partial row.
func TestChargeResetOutsideEpochs(t *testing.T) {
	at := epochsFrom(30, 600)
	early := strings.Replace(ride(hundred, at, append([]int{10}, at...)), ";-90.2778", ";-99.0000", 1)
	r := analyzed(t, counting(t), early+"601;"+dischargedAh+";0;Ah\n")
	if len(r.Intervals) != 1 || r.ChargeCheck == nil || r.ChargeCheck.Status != Consistent {
		t.Fatalf("%+v %+v", shape(r), r.ChargeCheck)
	}
}

// interleaved adds a temperature row 5 s after each full minute, inside the hold time of the current.
func interleaved(src string) string {
	rows := slices.Collect(strings.Lines(strings.TrimPrefix(src, longHeader)))
	for at := 5; at < 600; at += 60 {
		rows = append(rows, fmt.Sprintf("%d;%s1;20;℃\n", at, tempPrefix))
	}
	seconds := func(row string) (at int) {
		_, _ = fmt.Sscan(strings.SplitN(row, ";", 2)[0], &at)
		return at
	}
	slices.SortStableFunc(rows, func(a, b string) int { return seconds(a) - seconds(b) })
	return longHeader + strings.Join(rows, "")
}

// Only a new current sample may close a step. A held value must not bridge a gap or move a zero crossing.
func TestChargeCheckIgnoresUnrelatedRows(t *testing.T) {
	at := epochsFrom(0, 600)
	steady := ride(hundred, at, at)
	late := strings.Replace(steady, "\n60;"+current, "\n65;"+current, 1)
	const all, gap = 100 * 600 / 3600.0, 100 * 535 / 600.0
	for name, c := range map[string]struct {
		src               string
		coverage, out, in float64
	}{
		"steady":              {steady, 100, all, 0},
		"gap of 65 s":         {late, gap, all, 0},
		"gap without voltage": {without(late, 0, 600, voltage), gap, all, 0},
		"ramps through zero":  {ride(swinging, at, at), 100, 10 * 100 * 40 / 2 / 3600.0, 10 * 50 * 20 / 2 / 3600.0},
	} {
		want := analyzed(t, counting(t), c.src).ChargeCheck
		near(t, name+" coverage", want.Coverage, c.coverage)
		near(t, name+" output", want.Output.Integrated, c.out)
		near(t, name+" input", want.Input.Integrated, c.in)
		for form, in := range layouts(interleaved(c.src)) {
			if got := analyzed(t, counting(t), in).ChargeCheck; fmt.Sprintf("%+v", *got) != fmt.Sprintf("%+v", *want) {
				t.Errorf("%s, %s:\n got %+v\nwant %+v", name, form, *got, *want)
			}
		}
	}
}

func TestExtrapolationNamesItsSource(t *testing.T) {
	at := epochsFrom(0, 600)
	r := analyzed(t, counting(t), without(ride(hundred, at, at), 241, 419, voltage, current))
	has(t, strings.Join(r.ChargeCheck.Reasons, " "), "extrapolated from the mean current")
	has(t, strings.Join(r.Check.Reasons, " "), "extrapolated from the mean power")
}

func TestChargeCheckGapBound(t *testing.T) {
	at := epochsFrom(0, 600)
	c := analyzed(t, counting(t), without(ride(hundred, at, at), 241, 419, current)).ChargeCheck
	if c == nil || c.Status != Consistent {
		t.Fatalf("%+v", c)
	}
	near(t, "coverage", c.Coverage, 70)
	near(t, "integrated", c.Output.Integrated, 100*600/3600.0)
	near(t, "gaps", c.Output.Extrapolation, 100*180/3600.0)
}

// Counters read before an epoch miss the charge up to that epoch. The bound includes it at the peak current.
func TestChargeCheckEarlyCounters(t *testing.T) {
	polls := append(make([]int, 0, 11), 20)
	for _, e := range epochsFrom(60, 600) {
		polls = append(polls, e-25)
	}
	c := analyzed(t, counting(t), ride(hundred, epochsFrom(30, 600), polls)).ChargeCheck
	if c == nil || c.Status != Consistent {
		t.Fatalf("%+v", c)
	}
	near(t, "sampling", c.Output.Sampling, 100*25/3600.0)
	near(t, "input sampling", c.Input.Sampling, 100*25/3600.0)
	if off := c.Output.Integrated - c.Output.Counter; off < 0.4 || off > c.Output.Sampling {
		t.Fatalf("difference %v", off)
	}
}

func TestChargeSplitsAtTheSameBoundaries(t *testing.T) {
	watts := func(at int) float64 {
		if at >= 900 && at < 1800 {
			return 1000
		}
		return 40000
	}
	rec, err := record(trace(2400, 30, watts, epochsFrom(15, 2400),
		func(at int) bool { return at < 900 || at >= 1800 }), defaults(t))
	if err != nil || len(rec.runs) < 3 {
		t.Fatal(err)
	}
	for _, u := range rec.runs {
		near(t, "time", u.charge.time, u.tally.time)
		near(t, "Ah at 400 V", u.charge.out.energy*0.4, u.tally.out.energy)
	}
}

func TestChargeCheckLayoutsAndSigns(t *testing.T) {
	at := epochsFrom(30, 600)
	m := counters(opposite(), Opposite)
	other := resolved(t, m, variant(counterID, m))
	flip := strings.NewReplacer(chargedAh+";", chargedAh+";-", dischargedAh+";-", dischargedAh+";")
	for name, amps := range map[string]func(int) float64{"steady": hundred, "regeneration": swinging} {
		src := ride(amps, at, at)
		want := analyzed(t, counting(t), src)
		if want.ChargeCheck == nil || want.ChargeCheck.Status != Consistent {
			t.Fatalf("%s: %+v", name, want.ChargeCheck)
		}
		for _, in := range layouts(src) {
			same(t, analyzed(t, counting(t), in), want)
		}
		for form, in := range layouts(translate(flip.Replace(src))) {
			got := analyzed(t, other, in).ChargeCheck
			if got == nil || fmt.Sprintf("%+v", *got) != fmt.Sprintf("%+v", *want.ChargeCheck) {
				t.Errorf("%s, %s: %+v want %+v", name, form, got, want.ChargeCheck)
			}
		}
	}
}

// One counter cannot separate the directions, so such a mapping gets no comparison and no message.
func TestChargeCheckNeedsBothCounters(t *testing.T) {
	m := counters(mappings[0], Same)
	m.Sources = m.Sources[:len(m.Sources)-1]
	at := epochsFrom(0, 600)
	r := analyzed(t, resolved(t, m, variant(counterID, m)), ride(hundred, at, at))
	if r.ChargeCheck != nil || strings.Contains(lines(r.Validation(Profile{})), "Ah") {
		t.Fatalf("%+v", r.ChargeCheck)
	}
}
