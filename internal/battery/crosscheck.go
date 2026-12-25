package battery

import (
	"fmt"
	"math"
	"strings"
)

const (
	holdLimit   = 5.0  // s a voltage or current sample stays usable for a power sample
	stepLimit   = 60.0 // s between two power samples that may be joined
	calibration = 0.02 // assumed current sensor allowance as a share of integrated energy
	minCoverage = 50.0 // % of an interval covered by joined power samples
	nearlyAll   = 95.0 // % of an interval, so that the rest is too short for another direction
)

const (
	Consistent   = "consistent"
	Inconsistent = "inconsistent"
	Withheld     = "withheld"
	Unavailable  = "unavailable"
)

// flow accumulates one direction of integrated pack power in kWh or pack current in Ah.
type flow struct{ energy, spread, quant float64 }

func (f flow) plus(g flow) flow {
	return flow{f.energy + g.energy, f.spread + g.spread, f.quant + g.quant}
}

type tally struct {
	out, in flow
	time    float64
}

func (t tally) add(o tally) tally { return tally{t.out.plus(o.out), t.in.plus(o.in), t.time + o.time} }

// meter integrates one signal. It holds the last sample, the sum since the last epoch and the epochs inside an
// open step. Positive values leave the pack.
type meter struct {
	at, value, rate float64
	valid           bool
	acc             tally
	cuts            []cut
}

// account selects the tally of a run that a meter fills.
type account func(*run) *tally

func energyOf(u *run) *tally { return &u.tally }
func chargeOf(u *run) *tally { return &u.charge }

// cut marks an epoch inside an open step. The part before it belongs to run; -1 drops it.
type cut struct {
	at  float64
	run int
}

// integrate returns one linear step of dt seconds from p0 to p1 kW or A. spread and rate are its sampling and
// quantization bounds in the same unit. A sign change splits it at zero, each side taking its share by time.
func integrate(dt, p0, p1, spread, rate float64) tally {
	h := dt / 3600
	t := tally{time: dt}
	if p0*p1 >= 0 {
		f := flow{math.Abs(p0+p1) / 2 * h, spread * h, rate * h}
		if p0+p1 >= 0 {
			t.out = f
		} else {
			t.in = f
		}
		return t
	}
	x := p0 / (p0 - p1)
	first := flow{math.Abs(p0) / 2 * h * x, spread * h * x, rate * h * x}
	second := flow{math.Abs(p1) / 2 * h * (1 - x), spread * h * (1 - x), rate * h * (1 - x)}
	if p0 > 0 {
		t.out, t.in = first, second
	} else {
		t.in, t.out = first, second
	}
	return t
}

// sample joins a sample to the previous one. Epochs inside the step split it by linear interpolation,
// and each part goes to the run of its epoch. The rest waits for the next epoch.
func (m *meter) sample(runs []run, of account, t, value, rate float64) {
	if m.valid && t > m.at && t-m.at <= stepLimit {
		spread, q := math.Abs(value-m.value)/2, (rate+m.rate)/2
		from, p0 := m.at, m.value
		for _, c := range m.cuts {
			pc := m.value + (value-m.value)*(c.at-m.at)/(t-m.at)
			if part := integrate(c.at-from, p0, pc, spread, q); c.run >= 0 {
				sum := of(&runs[c.run])
				*sum = sum.add(part)
			}
			from, p0 = c.at, pc
		}
		m.acc = m.acc.add(integrate(t-from, p0, value, spread, q))
	}
	m.cuts = m.cuts[:0]
	m.at, m.value, m.rate, m.valid = t, value, rate, true
}

// attribute gives the integral up to an epoch to its run (-1 drops it). A step still open at the
// epoch is split when its closing sample arrives. Cuts of one run merge, so at most one is kept per run.
func (m *meter) attribute(runs []run, of account, at float64, run int) {
	if run >= 0 {
		sum := of(&runs[run])
		*sum = sum.add(m.acc)
	}
	m.acc = tally{}
	if !m.valid || at <= m.at || at-m.at > stepLimit {
		return
	}
	if n := len(m.cuts); n > 0 && m.cuts[n-1].run == run {
		m.cuts[n-1].at = at
		return
	}
	m.cuts = append(m.cuts, cut{at, run})
}

func (r *recorder) sample(t, power, rate float64) { r.meter.sample(r.runs, energyOf, t, power, rate) }

func (r *recorder) attribute(at float64, run int) {
	r.meter.attribute(r.runs, energyOf, at, run)
	r.amps.attribute(r.runs, chargeOf, at, run)
}

// resolution infers the reporting step of a decimal value from its written places.
func resolution(s string) float64 {
	s = strings.TrimSpace(strings.Replace(s, ",", ".", 1))
	_, frac, ok := strings.Cut(s, ".")
	if !ok {
		return 1
	}
	return math.Pow10(-len(frac))
}

// steps holds the resolutions of one pair of counters.
type steps struct{ charge, discharge float64 }

// gauges describes the counters of a recording. counts is false when the mapping cannot compare Ah or when the export
// has no Ah counter.
type gauges struct {
	energy, charge steps
	peak           float64 // A, the largest current sampled
	peakPower      float64 // kW
	counts         bool
}

func (r *recorder) gauges() gauges {
	_, in := r.lsb[ChargedCharge]
	_, out := r.lsb[DischargedCharge]
	return gauges{energy: steps{r.lsb[ChargedEnergy], r.lsb[DischargedEnergy]},
		charge: steps{r.lsb[ChargedCharge], r.lsb[DischargedCharge]}, peak: r.peak, peakPower: r.peakPower,
		counts: (in || out) && r.cur.reads(PackCurrent, ChargedCharge, DischargedCharge)}
}

// Comparison sets one counter against integrated V·I in kWh or integrated current in Ah.
type Comparison struct {
	Counter, Integrated                                float64
	Quantization, Sampling, Extrapolation, Calibration float64
}

func (c Comparison) Bound() float64 {
	return c.Quantization + c.Sampling + c.Extrapolation + c.Calibration
}

func (c Comparison) Agrees() bool { return math.Abs(c.Integrated-c.Counter) <= c.Bound()+1e-9 }

func compare(f flow, counter, step, scale, skew float64) Comparison {
	integrated := f.energy * scale
	return Comparison{Counter: counter, Integrated: integrated, Quantization: f.quant*scale + step,
		Sampling: f.spread*scale + skew, Extrapolation: integrated - f.energy, Calibration: calibration * integrated}
}

// CrossCheck compares output and input separately, so regeneration and charging never offset each other.
type CrossCheck struct {
	Output, Input Comparison
	Coverage      float64
	Status        string
	Reasons       []string `json:",omitempty"`
}

// source names the sampled signals of a check in its messages.
type source struct{ none, covers, mean string }

var (
	powerSource = source{"No two joined samples of pack voltage and current. Both must be at most 5 s apart, and the " +
		"next pair at most 60 s later.", "Voltage and current cover", "power"}
	currentSource = source{"No pack current samples within 60 s of each other.", "Current covers", "current"}
)

// check compares counter changes with a tally. skew bounds the flow between a counter sample and its epoch.
func (t tally) check(span, drawn, returned, skew float64, q steps, src source) *CrossCheck {
	if t.time == 0 || span <= 0 {
		return &CrossCheck{Status: Unavailable, Reasons: []string{src.none}}
	}
	c := &CrossCheck{Coverage: 100 * t.time / span}
	scale := span / t.time
	c.Output = compare(t.out, drawn, q.discharge, scale, skew)
	c.Input = compare(t.in, returned, q.charge, scale, skew)
	c.Status, c.Reasons = c.verdict(src)
	return c
}

// crossChecks needs a verified mapping. An agreement by chance must not look like evidence.
func (u run) crossChecks(r Report, g gauges) (energy, charge *CrossCheck) {
	skew := max(u.start.energyLag, u.end.energyLag) / 3600 * g.peakPower
	energy = u.tally.check(u.to-u.from, r.Drawn, r.Returned, skew, g.energy, powerSource)
	charge = u.chargeCheck(g)
	if !u.start.unknown {
		return energy, charge
	}
	withheld := func(c *CrossCheck) *CrossCheck {
		if c == nil || c.Status == Unavailable {
			return c
		}
		return &CrossCheck{Status: Withheld,
			Reasons: []string{"Nobody verified the sign of the pack current for this vehicle."}}
	}
	return withheld(energy), withheld(charge)
}

// chargeCheck compares the Ah counters with the integrated current. It never converts Ah to kWh.
func (u run) chargeCheck(g gauges) *CrossCheck {
	if !g.counts {
		return nil
	}
	for _, end := range []readings{u.start, u.end} {
		_, in := end.values[ChargedCharge]
		_, out := end.values[DischargedCharge]
		if !in || !out {
			return &CrossCheck{Status: Unavailable,
				Reasons: []string{"An Ah counter has no reading at an end of this interval."}}
		}
	}
	lag := max(u.start.lag, u.end.lag)
	switch {
	case u.flags&flagChargeReset != 0:
		return &CrossCheck{Status: Withheld, Reasons: []string{"An Ah counter reset or reversed in this interval."}}
	case lag > keySpread:
		return &CrossCheck{Status: Withheld, Reasons: []string{
			fmt.Sprintf("An Ah counter was sampled more than %.0f s before an end of this interval.", keySpread)}}
	}
	return u.charge.check(u.to-u.from, 0-u.change(DischargedCharge), u.change(ChargedCharge), lag/3600*g.peak,
		g.charge, currentSource)
}

// contradicts reports another net direction than that of the counters. It can come from the sign of the current, or
// from a part of the interval without samples.
func (c *CrossCheck) contradicts() bool {
	return (c.Output.Counter-c.Input.Counter)*(c.Output.Integrated-c.Input.Integrated) < 0 &&
		(!c.Output.Agrees() || !c.Input.Agrees())
}

// exceeds reports more in the samples than the counter has for the whole interval. The bound contains the energy or
// charge that the check adds for missing samples, so they cannot be the reason.
func (c Comparison) exceeds() bool { return c.Integrated > c.Counter+c.Bound()+1e-9 }

// opposed reports that the current flows against the counters, which only increase.
func (c *CrossCheck) opposed() bool {
	return c != nil && c.contradicts() && (c.Output.exceeds() || c.Input.exceeds())
}

func (c CrossCheck) verdict(src source) (string, []string) {
	if c.Coverage < minCoverage {
		return Withheld, []string{fmt.Sprintf("%s only %.0f%% of the interval.", src.covers, c.Coverage)}
	}
	if c.opposed() {
		return Withheld, []string{"The current sign is opposite to the counters. " +
			"The channel may use the other sign convention. Packtrace does not flip it."}
	}
	if c.Coverage < nearlyAll && c.contradicts() {
		return Withheld, []string{fmt.Sprintf("%s only %.0f%% of the interval, and the energy flows in the other direction "+
			"there. So they do not represent the interval.", src.covers, c.Coverage)}
	}
	var why []string
	if c.Coverage < 100 {
		why = append(why, fmt.Sprintf("%.0f%% of the interval is extrapolated from the mean %s.", 100-c.Coverage, src.mean))
	}
	status := Consistent
	if !c.Output.Agrees() {
		status, why = Inconsistent, append(why, "Integrated output differs from the discharge counter beyond the bound.")
	}
	if !c.Input.Agrees() {
		status, why = Inconsistent, append(why, "Integrated input differs from the charge counter beyond the bound.")
	}
	return status, why
}
