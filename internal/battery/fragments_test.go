package battery

import (
	"fmt"
	"math"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
)

// phase is a part of a synthetic trace. Positive power leaves the pack.
type phase struct {
	seconds int
	kw      func(second int) float64
	kmh     float64
}

func steadily(kw float64) func(int) float64 { return func(int) float64 { return kw } }

// brakingEvery gives a drive with 4 s of regeneration in each period.
func brakingEvery(period int, kw float64) func(int) float64 {
	return func(s int) float64 {
		if s%period < 4 {
			return -30
		}
		return kw
	}
}

const (
	coarse  = 0.01 // kWh, one step of a counter
	packKWh = 77.0
)

// poll writes one complete set every few seconds. The counters show only whole steps.
type poll struct {
	every             int
	step, soc         float64
	noOdometer, power bool
}

func (q poll) of(phases ...phase) string {
	every, step := q.every, q.step
	var b strings.Builder
	b.WriteString(longHeader)
	in, out, km, second := 0.0, 0.0, 0.0, 0
	whole := func(v float64) float64 { return math.Floor(v/step+1e-9) * step }
	write := func() {
		if second%every != 0 {
			return
		}
		fmt.Fprintf(&b, "%d;%s;%.1f;%%\n%d;%s;%.4f;kWh\n%d;%s;%.4f;kWh\n", second, display,
			q.soc+(in-out)/packKWh*100, second, charged, 500+whole(in), second, discharged, -1000-whole(out))
		if q.power {
			fmt.Fprintf(&b, "%d;%s;%.4f;Ah\n%d;%s;%.4f;Ah\n", second, chargedAh, 700+in*2.5, second, dischargedAh, -900-out*2.5)
		}
		if !q.noOdometer {
			fmt.Fprintf(&b, "%d;%s;%.0f;km\n", second, distance, 10000+math.Floor(km))
		}
	}
	write()
	for _, p := range phases {
		for s := range p.seconds {
			kwh := p.kw(s) / 3600
			in, out, km, second = in+max(-kwh, 0), out+max(kwh, 0), km+p.kmh/3600, second+1
			write()
			if q.power && sampled(second) {
				fmt.Fprintf(&b, "%d;%s;400.0;V\n%d;%s;%.1f;A\n", second, voltage, second, current, p.kw(s)*2.5)
			}
		}
	}
	return b.String()
}

func TestPollingRateDoesNotChangeTheIntervals(t *testing.T) {
	drive := phase{1200, steadily(40), 90}
	accepted := func(directions ...string) []want {
		out := make([]want, len(directions))
		for i, d := range directions {
			out[i] = want{d, Accepted}
		}
		return out
	}
	mixed := []want{{kindDischarge, Ambiguous}}
	for name, c := range map[string]struct {
		soc        float64
		noOdometer bool
		phases     []phase
		want       []want
		reason     string
	}{
		"drive, then 11 kW": {80, false, []phase{drive, {2400, steadily(-11), 0}},
			accepted(kindDischarge, kindRecharge), ""},
		"drive, then a long charge with 2 kW": {80, false, []phase{drive, {5 * 3600, steadily(-2), 0}},
			accepted(kindDischarge, kindRecharge), ""},
		"11 kW alone":               {40, false, []phase{{3600, steadily(-11), 0}}, accepted(kindRecharge), ""},
		"11 kW without an odometer": {40, true, []phase{{3600, steadily(-11), 0}}, accepted(kindRecharge), ""},
		"too little for a charge":   {60, false, []phase{{1800, steadily(-3.6), 0}, drive}, mixed, "external charge"},
		"small charge between two drives": {80, false, []phase{drive, {500, steadily(-3.6), 0}, drive},
			accepted(kindDischarge), "Includes brief input without recorded motion"},
		"drive with 360 brakings": {100, false, []phase{{4 * 3600, brakingEvery(40, 17), 65}},
			accepted(kindDischarge), "regenerative"},
		"drive without an odometer": {90, true, []phase{{2 * 3600, steadily(12), 0}}, accepted(kindDischarge), ""},
		"charge, stop of 5 min, more": {40, false, []phase{{2400, steadily(-11), 0}, {300, steadily(0), 0},
			{2400, steadily(-11), 0}}, accepted(kindRecharge), ""},
		"charge, drive, charge": {40, false, []phase{{2400, steadily(-11), 0}, drive, {2400, steadily(-11), 0}},
			accepted(kindRecharge, kindDischarge, kindRecharge), ""},
	} {
		t.Run(name, func(t *testing.T) {
			var first []Interval
			for _, step := range []float64{0.0001, coarse} {
				for _, every := range []int{1, 2, 3, 5, 10} {
					r, err := Analyze([]string{poll{every, step, c.soc, c.noOdometer, false}.of(c.phases...)})
					if err != nil {
						t.Errorf("every %d s with steps of %v kWh: %v", every, step, err)
						continue
					}
					if got := shape(r); fmt.Sprint(got) != fmt.Sprint(c.want) ||
						!strings.Contains(fmt.Sprint(r.Intervals[0].Reasons), c.reason) {
						t.Errorf("every %d s with steps of %v kWh: %v %v", every, step, got, r.Intervals[0].Reasons)
						continue
					}
					if first == nil {
						first = r.Intervals
					}
					alike(t, fmt.Sprintf("every %d s with steps of %v kWh", every, step), r.Intervals, first)
				}
			}
		})
	}
}

// alike accepts the difference of one counter step and of the time until it appears.
func alike(t *testing.T, name string, got, want []Interval) {
	t.Helper()
	const slack = 30 // s, a step at 2 kW takes 18 s
	for i, iv := range got {
		w := want[i]
		if math.Abs(iv.From-w.From) > slack || math.Abs(iv.To-w.To) > slack ||
			math.Abs(iv.Drawn-w.Drawn) > 0.25 || math.Abs(iv.Returned-w.Returned) > 0.05 {
			t.Errorf("%s, interval %d: %s with %.2f and %.2f kWh, want %s with %.2f and %.2f kWh", name, i, iv.Span(),
				iv.Drawn, iv.Returned, w.Span(), w.Drawn, w.Returned)
		}
		if fmt.Sprint(iv.Reasons) != fmt.Sprint(w.Reasons) {
			t.Errorf("%s, interval %d: %q, want %q", name, i, iv.Reasons, w.Reasons)
		}
	}
}

// sampled gives power samples between the complete sets, so that each step of the integral crosses a set.
func sampled(second int) bool { return second%5 == 3 }

// The integral of the current belongs to a run. It must follow the run when the recorder makes room. With a set every
// 2 or 3 s, a part of it can still wait for the next sample then.
func TestChargeCheckSurvivesManyChanges(t *testing.T) {
	const seconds = 4 * 3600
	kw := brakingEvery(40, 17)
	var want tally // Ah
	last := 0
	for second := 1; second <= seconds; second++ {
		if !sampled(second) {
			continue
		}
		if last > 0 {
			want = want.add(integrate(float64(second-last), kw(last-1)*2.5, kw(second-1)*2.5, 0, 0))
		}
		last = second
	}
	full := seconds / want.time // the check extends the samples to the whole interval
	for _, every := range []int{2, 3, 10} {
		r := analyzed(t, counting(t), poll{every, 0.0001, 100, false, true}.of(phase{seconds, kw, 65}))
		if len(r.Intervals) != 1 || r.ChargeCheck == nil || r.Check == nil {
			t.Fatal(every, shape(r))
		}
		near(t, "output", r.ChargeCheck.Output.Integrated, want.out.energy*full)
		near(t, "input", r.ChargeCheck.Input.Integrated, want.in.energy*full)
		if r.ChargeCheck.Coverage < 99 || r.Check.Coverage < 99 {
			t.Errorf("every %d s: %+v %+v", every, r.ChargeCheck, r.Check)
		}
	}
}

// randomRuns gives closed runs as the recorder makes them, with whole numbers so that every sum is exact.
func randomRuns(rng *rand.Rand, n int) []run {
	kinds := []mode{modeDrive, modeDrive, modeCharge, modeCharge, modeIdle, modeIdle, modeGap, modeReset}
	runs := make([]run, 0, n)
	at := readings{values: map[Signal]float64{SoCDisplay: 50, ChargedEnergy: 500, DischargedEnergy: -1000, Odometer: 10}}
	now := 0.0
	for len(runs) < n {
		u := run{mode: kinds[rng.IntN(len(kinds))], start: at, from: now, low: at.values[SoCDisplay],
			high: at.values[SoCDisplay]}
		if k := len(runs); k > 0 && runs[k-1].mode == u.mode && u.mode != modeReset {
			continue
		}
		at = at.clone()
		seconds := float64(1 + rng.IntN(300))
		switch u.mode {
		case modeDrive:
			if rng.IntN(3) > 0 {
				at.values[Odometer]++
				at.values[DischargedEnergy] -= float64(rng.IntN(2))
				at.values[SoCDisplay] -= float64(rng.IntN(3))
			}
		case modeCharge:
			at.values[ChargedEnergy] += 0.25
			at.values[SoCDisplay] += float64(rng.IntN(5))
			u.flags = []flags{flagRegen, flagStill}[rng.IntN(2)]
		case modeIdle:
			seconds *= float64(1 + rng.IntN(4))
			at.values[SoCDisplay] -= float64(rng.IntN(2))
		}
		now += seconds
		u.end, u.to, u.covered = at, now, seconds
		u.tally.time = seconds
		u.low, u.high = min(u.low, at.values[SoCDisplay]), max(u.high, at.values[SoCDisplay])
		u.rebound, u.slump = max(0, u.end.values[SoCDisplay]-u.start.values[SoCDisplay]), u.high-at.values[SoCDisplay]
		runs = append(runs, u)
	}
	return runs
}

func described(runs []run) string {
	var b strings.Builder
	for _, u := range runs {
		fmt.Fprintln(&b, u.mode, u.from, u.to, u.start.values, u.end.values, u.covered, u.low, u.high, u.rebound, u.slump,
			u.flags, u.tally.time)
	}
	return b.String()
}

func TestEarlySettlingChangesNoRun(t *testing.T) {
	rng := rand.New(rand.NewPCG(1, 2))
	for range 3000 {
		all := randomRuns(rng, 1+rng.IntN(60))
		want := described(settle(slices.Clone(all)))
		var early []run
		for _, u := range all {
			if early = append(early, u); rng.IntN(4) == 0 {
				early = settleClosed(early)
			}
		}
		if got := described(settle(early)); got != want {
			t.Fatalf("runs\n%sgot\n%swant\n%s", described(all), got, want)
		}
	}
}

// Real changes of the direction still have a limit, because each one is an interval with all its readings.
func TestTooManyRealChangesAreRefused(t *testing.T) {
	phases := make([]phase, 0, 2*maxRuns)
	for range maxRuns {
		phases = append(phases, phase{60, steadily(300), 90}, phase{120, steadily(0), 0},
			phase{60, steadily(-300), 0})
	}
	src := poll{10, coarse, 50, false, false}
	if r, err := Analyze([]string{src.of(phases[:3*200]...)}); err != nil || len(r.Intervals) != 400 {
		t.Error(len(r.Intervals), err)
	}
	_, err := Analyze([]string{src.of(phases...)})
	if err == nil || !strings.Contains(err.Error(), "too many direction changes") {
		t.Error(err)
	}
}
